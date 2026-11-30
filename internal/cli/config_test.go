package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/meatlover/modelpick/internal/app/apptest"
)

func TestConfigOutput(t *testing.T) {
	data, err := os.ReadFile("../../examples/config.json")
	if err != nil {
		t.Fatal(err)
	}
	claude, codex, goFake := apptest.NewFake("claude"), apptest.NewFake("codex"), apptest.NewFake("opencode-go")
	d := apptest.NewDeps(t, string(data), claude, codex, goFake)

	stdout, stderr, code := run(d, "config")
	if code != 0 {
		t.Fatalf("exit %d; stderr %q", code, stderr)
	}
	var got struct {
		Settings struct {
			Minutes    float64 `json:"min_call_interval_minutes"`
			DefaultCap float64 `json:"default_cap"`
		} `json:"settings"`
		Accounts  map[string]map[string]any `json:"accounts"`
		Schedules map[string]struct {
			Days []string `json:"days"`
			UTC  []string `json:"utc"`
		} `json:"schedules"`
		Profiles map[string][]struct {
			Account  string    `json:"account"`
			Cap      []float64 `json:"cap"`
			Uncapped bool      `json:"uncapped"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if got.Settings.DefaultCap != 95 || got.Settings.Minutes != 15 {
		t.Errorf("settings = %+v", got.Settings)
	}
	if p := got.Accounts["claude-secondary"]["config_dir"]; p != "/home/u/.claude-secondary" {
		t.Errorf("claude-secondary config_dir = %v, want absolute", p)
	}
	if s := got.Schedules["deepseek-peak"]; len(s.Days) != 5 || s.UTC[1] != "06:00-10:00" {
		t.Errorf("schedule as written lost: %+v", s)
	}
	cd := got.Profiles["coder-difficult"]
	if len(cd) != 4 || !cd[3].Uncapped || cd[0].Uncapped || len(cd[1].Cap) != 3 || cd[1].Cap[2] != 95 {
		t.Errorf("coder-difficult = %+v", cd)
	}
	if strings.Contains(stdout, `"uncapped": false`) {
		t.Errorf("uncapped must appear only when true:\n%s", stdout)
	}
	for _, f := range []*apptest.Fake{claude, codex, goFake} {
		if f.TotalUsage() != 0 || len(f.CredCalls) != 0 {
			t.Errorf("%s adapter was touched: usage %v creds %v", f.Vendor(), f.Calls, f.CredCalls)
		}
	}
}

func TestConfigRejectsArgsAndBadConfig(t *testing.T) {
	d := apptest.NewDeps(t, testConfig)
	if _, _, code := run(d, "config", "extra"); code != 1 {
		t.Errorf("extra arg exit %d, want 1", code)
	}
	bad := apptest.NewDeps(t, `{"version": 2}`)
	if _, stderr, code := run(bad, "config"); code != 1 || !strings.Contains(stderr, "version") {
		t.Errorf("bad config: code %d stderr %q", code, stderr)
	}
}

// The whole output for a choice limited to a schedule (allow_during, which
// the UI's Allow chip writes) and a pace cap: a golden, so a field the
// output drops shows as a diff.
func TestConfigOutputGoldenAllowDuring(t *testing.T) {
	d := apptest.NewDeps(t, `{"version":1,
 "accounts":{"codex-main":{"vendor":"codex","codex_home":"~/.codex"}},
 "schedules":{"peak":{"days":["mon"],"utc":["06:00-10:00"]}},
 "profiles":{"p":[
  {"account":"codex-main","model":"gpt-6.1-sol","thinking":"high","cap":[90,"pace+10"],"allow_during":["peak"]},
  {"account":"codex-main","model":"gpt-6.1-sol","thinking":null,"skip_during":["peak"]}]}}`)
	const want = `{
  "settings": {
    "min_call_interval_minutes": 15,
    "default_cap": 95,
    "login_expiry_warning_days": 7
  },
  "accounts": {
    "codex-main": {
      "vendor": "codex",
      "codex_home": "/home/u/.codex"
    }
  },
  "schedules": {
    "peak": {
      "days": [
        "mon"
      ],
      "utc": [
        "06:00-10:00"
      ]
    }
  },
  "profiles": {
    "p": [
      {
        "account": "codex-main",
        "model": "gpt-6.1-sol",
        "thinking": "high",
        "cap": [
          90,
          "pace+10"
        ],
        "allow_during": [
          "peak"
        ]
      },
      {
        "account": "codex-main",
        "model": "gpt-6.1-sol",
        "thinking": null,
        "uncapped": true,
        "skip_during": [
          "peak"
        ]
      }
    ]
  }
}
`
	stdout, stderr, code := run(d, "config")
	if code != 0 || stdout != want {
		t.Fatalf("exit %d, stderr %q; got\n%s\nwant\n%s", code, stderr, stdout, want)
	}
}

func TestConfIsConfigAlias(t *testing.T) {
	d := apptest.NewDeps(t, testConfig)
	wantOut, wantErr, wantCode := run(d, "config")
	if wantCode != 0 || wantOut == "" {
		t.Fatalf("config baseline: exit %d, stdout %q", wantCode, wantOut)
	}
	gotOut, gotErr, gotCode := run(d, "conf")
	if gotOut != wantOut || gotErr != wantErr || gotCode != wantCode {
		t.Errorf("conf = (%q, %q, %d), want config's (%q, %q, %d)", gotOut, gotErr, gotCode, wantOut, wantErr, wantCode)
	}
	_, confErr, confCode := run(d, "conf", "x")
	_, cfgErr, _ := run(d, "config", "x")
	if confCode != 1 || confErr != cfgErr || !strings.Contains(confErr, "config: unexpected argument") {
		t.Errorf("conf x: exit %d stderr %q, want exit 1 and config's %q", confCode, confErr, cfgErr)
	}
	if !strings.Contains(usageText, "(alias: conf)") {
		t.Errorf("usage lacks the alias note:\n%s", usageText)
	}
}

// A group prints in the file's shape: load_balance, then its members in the
// existing choice layout.
func TestConfigOutputGroup(t *testing.T) {
	d := apptest.NewDeps(t, `{"version":1,
 "accounts":{"codex-main":{"vendor":"codex","codex_home":"~/.codex"}},
 "profiles":{"p":[
  {"load_balance":"random","choices":[
   {"account":"codex-main","model":"gpt-6.1-sol","thinking":"high","cap":[90]},
   {"account":"codex-main","model":"gpt-6.1-sol","thinking":null}]},
  {"account":"codex-main","model":"gpt-6.1-sol","thinking":"low","cap":[80]}]}}`)
	const want = `    "p": [
      {
        "load_balance": "random",
        "choices": [
          {
            "account": "codex-main",
            "model": "gpt-6.1-sol",
            "thinking": "high",
            "cap": [
              90
            ]
          },
          {
            "account": "codex-main",
            "model": "gpt-6.1-sol",
            "thinking": null,
            "uncapped": true
          }
        ]
      },
      {
        "account": "codex-main",
        "model": "gpt-6.1-sol",
        "thinking": "low",
        "cap": [
          80
        ]
      }
    ]
`
	stdout, stderr, code := run(d, "config")
	if code != 0 || !strings.Contains(stdout, want) {
		t.Fatalf("exit %d, stderr %q; got\n%s\nwant it to contain\n%s", code, stderr, stdout, want)
	}
}

// An account's max_used shows in its entry, after its locator fields, and
// only when set.
func TestConfigOutputMaxUsed(t *testing.T) {
	d := apptest.NewDeps(t, `{"version":1,"accounts":{
 "claude-main":{"vendor":"claude","config_dir":"~/.claude","max_used":95},
 "claude-two":{"vendor":"claude","config_dir":"~/.claude-two"}},
 "profiles":{"p":[{"account":"claude-main","model":"m","thinking":null}]}}`)
	stdout, stderr, code := run(d, "config")
	if code != 0 {
		t.Fatalf("exit %d; stderr %q", code, stderr)
	}
	var got struct {
		Accounts map[string]json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	compact := func(raw json.RawMessage) string {
		var b strings.Builder
		for _, f := range strings.Fields(string(raw)) {
			b.WriteString(f)
		}
		return b.String()
	}
	if a := compact(got.Accounts["claude-main"]); a != `{"vendor":"claude","config_dir":"/home/u/.claude","max_used":95}` {
		t.Errorf("claude-main = %s", a)
	}
	if a := compact(got.Accounts["claude-two"]); a != `{"vendor":"claude","config_dir":"/home/u/.claude-two"}` {
		t.Errorf("claude-two = %s", a)
	}
}
