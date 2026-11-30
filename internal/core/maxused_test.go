package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/meatlover/modelpick/internal/adapter"
)

// ceilingConfig has claude-main with max_used 95 (plus extra account
// fields), claude-secondary without a ceiling, and profile p.
func ceilingConfig(t *testing.T, settings, profile string) *Config {
	t.Helper()
	data := `{"version": 1,` + settings + `
  "accounts": {
    "claude-main": {"vendor": "claude", "config_dir": "~/.claude", "max_used": 95},
    "claude-secondary": {"vendor": "claude", "config_dir": "~/.claude-secondary"}
  },
  "profiles": {"p": ` + profile + `}}`
	cfg, err := Parse([]byte(data), "inline.json", "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

const (
	mainOpus  = `{"account": "claude-main", "model": "claude-opus-5-5", "thinking": "high"`
	secSonnet = `{"account": "claude-secondary", "model": "claude-sonnet-5-5", "thinking": "medium"}`
)

func pickCeiling(t *testing.T, settings, first string, ws ...adapter.Window) (Result, *fakeEnv) {
	t.Helper()
	cfg := ceilingConfig(t, settings, `[`+first+`, `+secSonnet+`]`)
	env := &fakeEnv{usage: map[string]AccountState{"claude-main": {Reading: reading(noon, ws...)}}}
	return Pick(cfg, "p", noon, env, nil), env
}

func wantPickedAccount(t *testing.T, r Result, account string) {
	t.Helper()
	if r.Account == nil || *r.Account != account {
		t.Fatalf("picked %v, want %s (skipped %+v)", r.Account, account, r.Skipped)
	}
}

// A pace+50 choice whose pace line allows 99% is still held to the
// account's ceiling: 96% used is skipped and the next choice is picked.
func TestMaxUsedBlocksUnderPace(t *testing.T) {
	// resets in 51% of the window: elapsed 49%, so pace+50 allows 99%.
	r, _ := pickCeiling(t, "", mainOpus+`, "cap": ["pace+50"]}`, paceWin(7*day, 96, 7*day*51/100))
	wantSkip(t, r, "7d window 96% >= max_used 95")
	wantPickedAccount(t, r, "claude-secondary")
}

// Used exactly at the ceiling blocks: the comparison is >=, not >. The
// choice is uncapped, so only the ceiling can block it.
func TestMaxUsedAtCeilingBlocks(t *testing.T) {
	r, _ := pickCeiling(t, "", mainOpus+`}`, win("weekly", 7*day, 95))
	wantSkip(t, r, "7d window 95% >= max_used 95")
	wantPickedAccount(t, r, "claude-secondary")
}

func TestMaxUsedJustUnderPasses(t *testing.T) {
	r, _ := pickCeiling(t, "", mainOpus+`, "cap": ["pace+50"]}`, paceWin(7*day, 94.9, 7*day*51/100))
	wantPickedAccount(t, r, "claude-main")
}

// An uncapped choice of an account with a ceiling reads usage and obeys it.
func TestMaxUsedUncappedChoiceReadsUsage(t *testing.T) {
	r, env := pickCeiling(t, "", mainOpus+`}`, win("weekly", 7*day, 96))
	wantSkip(t, r, "7d window 96% >= max_used 95")
	wantPickedAccount(t, r, "claude-secondary")
	if env.called["claude-main"] != 1 {
		t.Errorf("usage calls for claude-main = %d, want 1", env.called["claude-main"])
	}
	r, _ = pickCeiling(t, "", mainOpus+`}`, win("weekly", 7*day, 94.9))
	wantPickedAccount(t, r, "claude-main")
}

func TestMaxUsedUncappedUnknownUsage(t *testing.T) {
	cfg := ceilingConfig(t, "", `[`+mainOpus+`}, `+secSonnet+`]`)
	r := Pick(cfg, "p", noon, &fakeEnv{}, nil)
	wantSkip(t, r, "usage unknown (see errors)")
	wantPickedAccount(t, r, "claude-secondary")
}

// An uncapped choice of an account without a ceiling makes no usage call,
// even when another account in the file has one.
func TestMaxUsedOnlyItsAccountReadsUsage(t *testing.T) {
	cfg := ceilingConfig(t, "", `[`+secSonnet+`]`)
	// A reading is there, so only the call count can tell a read happened.
	env := &fakeEnv{usage: map[string]AccountState{"claude-secondary": {Reading: reading(noon, win("weekly", 7*day, 10))}}}
	wantPickedAccount(t, Pick(cfg, "p", noon, env, nil), "claude-secondary")
	if n := env.totalCalls(); n != 0 {
		t.Errorf("usage calls = %d, want 0", n)
	}
}

// When the choice's own cap blocks too, its reason is the one reported,
// even if the ceiling blocks an earlier window.
func TestMaxUsedCapReasonWins(t *testing.T) {
	r, _ := pickCeiling(t, "", mainOpus+`, "cap": [99, 98]}`,
		win("session", 5*hour, 96), win("weekly", 7*day, 99))
	wantSkip(t, r, "7d window 99% >= cap 98")
}

// A pace cap on a window with no reset time falls back to default_cap; the
// ceiling still applies below it.
func TestMaxUsedPaceNoResetFallback(t *testing.T) {
	r, _ := pickCeiling(t, `"settings": {"default_cap": 99},`, mainOpus+`, "cap": ["pace+10"]}`,
		adapter.Window{Label: "w", Length: 7 * day, UsedPct: 96})
	wantSkip(t, r, "7d window 96% >= max_used 95")
}

func TestMaxUsedUnrecognisedWindow(t *testing.T) {
	r, _ := pickCeiling(t, `"settings": {"default_cap": 99},`, mainOpus+`, "cap": []}`,
		win("weekly", 7*day, 10), adapter.Window{Label: "odd", UsedPct: 96, ResetsAt: later})
	wantSkip(t, r, "? window 96% >= max_used 95")
}

// Windows scoped to another model do not apply to the choice, so neither
// its cap nor the ceiling reads them.
func TestMaxUsedIgnoresOtherModelsWindows(t *testing.T) {
	fable := win("fable", 7*day, 99)
	fable.ScopeModelName = "Fable"
	r, _ := pickCeiling(t, "", mainOpus+`}`, win("weekly", 7*day, 10), fable)
	wantPickedAccount(t, r, "claude-main")
}

func TestMaxUsedInGroup(t *testing.T) {
	cfg := ceilingConfig(t, "", `[{"load_balance": "random", "choices": [`+mainOpus+`}, `+secSonnet+`]}]`)
	env := &fakeEnv{usage: map[string]AccountState{"claude-main": {Reading: reading(noon, win("weekly", 7*day, 96))}}}
	first := func(n int, swap func(i, j int)) {} // try members in file order
	r := Pick(cfg, "p", noon, env, first)
	wantSkip(t, r, "7d window 96% >= max_used 95")
	wantPickedAccount(t, r, "claude-secondary")
}

func TestMaxUsedConfig(t *testing.T) {
	cfg := ceilingConfig(t, "", `[`+secSonnet+`]`)
	if want := map[string]float64{"claude-main": 95}; !reflect.DeepEqual(cfg.MaxUsed, want) {
		t.Errorf("MaxUsed = %v, want %v", cfg.MaxUsed, want)
	}
	// account_ref is unchanged: the ceiling is pick policy, not a locator.
	if a := cfg.Accounts["claude-main"]; a != (adapter.Account{Name: "claude-main", Vendor: "claude", ConfigDir: "/home/u/.claude"}) {
		t.Errorf("account = %+v", a)
	}
}

func TestMaxUsedZeroIsKept(t *testing.T) {
	src := `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":"~/.c","max_used":0}}}`
	cfg, err := Parse([]byte(src), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := cfg.MaxUsed["a"]; !ok || m != 0 {
		t.Errorf("MaxUsed[a] = %v, %v; want 0, true", m, ok)
	}
	if out := string(mustDoc(t, src).Encode()); !strings.Contains(out, `"max_used": 0`) {
		t.Errorf("max_used 0 dropped:\n%s", out)
	}
}

func TestMaxUsedEncode(t *testing.T) {
	src := `{"version":1,"accounts":{
 "b":{"max_used":92.5,"key_line":2,"key_file":"~/k","vendor":"opencode-go"},
 "a":{"vendor":"claude","config_dir":"~/.c"}}}`
	out := string(mustDoc(t, src).Encode())
	want := `    "a": {
      "vendor": "claude",
      "config_dir": "~/.c"
    },
    "b": {
      "vendor": "opencode-go",
      "key_file": "~/k",
      "key_line": 2,
      "max_used": 92.5
    }`
	if !strings.Contains(out, want) {
		t.Errorf("Encode:\n%s\nwant to contain:\n%s", out, want)
	}
	if strings.Count(out, "max_used") != 1 {
		t.Errorf("max_used written for an account without one:\n%s", out)
	}
	again, err := Parse([]byte(out), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]float64{"b": 92.5}; !reflect.DeepEqual(again.MaxUsed, want) {
		t.Errorf("after a round trip MaxUsed = %v, want %v", again.MaxUsed, want)
	}
}

func TestMaxUsedValidation(t *testing.T) {
	acct := func(v string) string {
		return `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":"/c","max_used":` + v + `}}}`
	}
	cases := []struct{ name, val, msg string }{
		{"above 100", "100.5", "must be between 0 and 100"},
		{"negative", "-1", "must be between 0 and 100"},
		{"string", `"95"`, "must be a number"},
		{"boolean", "true", "must be a number"},
		{"null", "null", "max_used must not be null: omit max_used for no ceiling"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(acct(c.val)), "c.json", "/h")
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v, want *ConfigError", err)
			}
			if ce.Field != "accounts.a.max_used" || ce.Msg != c.msg {
				t.Errorf("got %s: %s, want accounts.a.max_used: %s", ce.Field, ce.Msg, c.msg)
			}
		})
	}
	for _, v := range []string{"0", "100", "95"} {
		if _, err := Parse([]byte(acct(v)), "c.json", "/h"); err != nil {
			t.Errorf("max_used %s: %v", v, err)
		}
	}
}
