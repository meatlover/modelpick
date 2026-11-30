package core

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExampleConfigParses(t *testing.T) {
	cfg, err := Load("../../examples/config.json", "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Accounts["claude-secondary"].ConfigDir; got != "/home/u/.claude-secondary" {
		t.Errorf("ConfigDir = %q", got)
	}
	if cfg.Accounts["go-2"].Name != "go-2" || cfg.Accounts["go-2"].KeyLine != 2 {
		t.Errorf("go-2 = %+v", cfg.Accounts["go-2"])
	}
	cd := cfg.Profiles["coder-difficult"]
	if cd[3].Capped {
		t.Error("coder-difficult[3] must be uncapped")
	}
	if !cd[1].Capped || !reflect.DeepEqual(cd[1].Cap, []CapElem{{CapFixed, 90}, {CapFixed, 98}, {CapFixed, 95}}) {
		t.Errorf("coder-difficult[1].Cap = %v capped=%v", cd[1].Cap, cd[1].Capped)
	}
	if th := cfg.Profiles["tester"][0].Thinking; th != nil {
		t.Errorf("tester[0].Thinking = %q, want nil", *th)
	}
	if got := cfg.Profiles["tester"][0].SkipDuring; !reflect.DeepEqual(got, []string{"deepseek-peak"}) {
		t.Errorf("SkipDuring = %v", got)
	}
	if cfg.Settings.MinCallInterval != 15*time.Minute || cfg.Settings.DefaultCap != 95 {
		t.Errorf("Settings = %+v", cfg.Settings)
	}
	if got := cfg.ProfileNames(); !reflect.DeepEqual(got, []string{"coder-difficult", "reviewer", "tester"}) {
		t.Errorf("ProfileNames = %v", got)
	}
	if r := cfg.Profiles["reviewer"]; len(r) != 4 || r[0].Group == 0 || r[0].Group != r[2].Group || r[3].Group != 0 || r[0].LoadBalance != "random" {
		t.Errorf("reviewer = %+v, want a random group of go-1..go-3 then a plain choice", r)
	}
	if len(cfg.Schedules["deepseek-peak"].Rules[0].Ranges) != 2 {
		t.Errorf("schedule = %+v", cfg.Schedules["deepseek-peak"])
	}
}

const minimal = `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":"~/.c"}},
"profiles":{"p":[{"account":"a","model":"m","thinking":null}]}}`

func TestOpencodeLoginAccount(t *testing.T) {
	cfg, err := Parse([]byte(`{"version":1,"accounts":{"a":{"vendor":"opencode-go"}}}`), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if a := cfg.Accounts["a"]; a.Vendor != "opencode-go" || a.KeyFile != "" || a.KeyLine != 0 {
		t.Errorf("account = %+v, want a bare opencode-go account", a)
	}
}

func TestCopilotAccountNoLocator(t *testing.T) {
	cfg, err := Parse([]byte(`{"version":1,"accounts":{"a":{"vendor":"copilot"}}}`), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if a := cfg.Accounts["a"]; a.Vendor != "copilot" || a.ConfigDir != "" || a.KeyFile != "" {
		t.Errorf("account = %+v, want a bare copilot account", a)
	}
}

func TestDefaultsApplyWhenSettingsOmitted(t *testing.T) {
	cfg, err := Parse([]byte(minimal), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Settings.MinCallInterval != 15*time.Minute || cfg.Settings.DefaultCap != 95 {
		t.Errorf("Settings = %+v", cfg.Settings)
	}
}

func TestEmptyCapArrayIsCapped(t *testing.T) {
	doc := strings.Replace(minimal, `"thinking":null`, `"thinking":null,"cap":[]`, 1)
	cfg, err := Parse([]byte(doc), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if c := cfg.Profiles["p"][0]; !c.Capped || len(c.Cap) != 0 {
		t.Errorf("choice = %+v", c)
	}
}

func TestSettingsOverride(t *testing.T) {
	doc := strings.Replace(minimal, `"accounts"`, `"settings":{"min_call_interval_minutes":5,"default_cap":80},"accounts"`, 1)
	cfg, err := Parse([]byte(doc), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Settings.MinCallInterval != 5*time.Minute || cfg.Settings.DefaultCap != 80 {
		t.Errorf("Settings = %+v", cfg.Settings)
	}
}

func TestValidationErrors(t *testing.T) {
	const acc = `"accounts":{"a":{"vendor":"claude","config_dir":"/c"}}`
	const sch = `"schedules":{"peak":{"days":["mon"],"utc":["01:00-04:00"]}}`
	prof := func(choice string) string {
		return `{"version":1,` + acc + `,` + sch + `,"profiles":{"tester":[` + choice + `]}}`
	}
	ok := `{"account":"a","model":"m","thinking":null}`
	cases := []struct {
		name, doc, field, msg string
	}{
		{"unknown top key", `{"version":1,"bogus":1}`, "bogus", "unknown key"},
		{"unknown choice key", prof(ok + `,{"account":"a","model":"m","thinking":null,"bogus":1}`), "profiles.tester[1].bogus", "unknown key"},
		{"unknown account key", `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":"/c","x":1}}}`, "accounts.a.x", "unknown key"},
		{"version missing", `{}`, "version", "must be 1"},
		{"version 2", `{"version":2}`, "version", "must be 1"},
		{"unknown vendor", `{"version":1,"accounts":{"a":{"vendor":"gpt"}}}`, "accounts.a.vendor", `unknown vendor "gpt"`},
		{"claude missing dir", `{"version":1,"accounts":{"a":{"vendor":"claude"}}}`, "accounts.a.config_dir", `required for vendor "claude"`},
		{"claude with codex_home", `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":"/c","codex_home":"/x"}}}`, "accounts.a.codex_home", `not valid for vendor "claude"`},
		{"codex with config_dir", `{"version":1,"accounts":{"a":{"vendor":"codex","codex_home":"/x","config_dir":"/c"}}}`, "accounts.a.config_dir", `not valid for vendor "codex"`},
		{"go missing key_line", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_file":"/k"}}}`, "accounts.a.key_line", "required with key_file"},
		{"go key_line 0", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_file":"/k","key_line":0}}}`, "accounts.a.key_line", "required with key_file"},
		{"go key_line without key_file", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_line":1}}}`, "accounts.a.key_file", "required with key_line"},
		{"go key_line negative", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_file":"/k","key_line":-1}}}`, "accounts.a.key_line", "must be >= 1"},
		{"copilot with config_dir", `{"version":1,"accounts":{"a":{"vendor":"copilot","config_dir":"/c"}}}`, "accounts.a.config_dir", `not valid for vendor "copilot"`},
		{"copilot with key_file", `{"version":1,"accounts":{"a":{"vendor":"copilot","key_file":"/k","key_line":1}}}`, "accounts.a.key_file", `not valid for vendor "copilot"`},
		{"go with config_dir", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_file":"/k","key_line":1,"config_dir":"/c"}}}`, "accounts.a.config_dir", `not valid for vendor "opencode-go"`},
		{"unknown account", prof(`{"account":"zz","model":"m","thinking":null}`), "profiles.tester[0].account", `unknown account "zz"`},
		{"unknown schedule", prof(ok + `,{"account":"a","model":"m","thinking":null,"skip_during":["deepseek-peek"]}`), "profiles.tester[1].skip_during", `unknown schedule "deepseek-peek"`},
		{"cap above 100", prof(`{"account":"a","model":"m","thinking":null,"cap":[90,101]}`), "profiles.tester[0].cap[1]", "must be between 0 and 100"},
		{"cap negative", prof(`{"account":"a","model":"m","thinking":null,"cap":[-1]}`), "profiles.tester[0].cap[0]", "must be between 0 and 100"},
		{"cap null", prof(`{"account":"a","model":"m","thinking":null,"cap":null}`), "profiles.tester[0].cap", "cap must not be null: omit cap for no limit"},
		{"cap null element", prof(`{"account":"a","model":"m","thinking":null,"cap":[90,null]}`), "profiles.tester[0].cap[1]", "must be a number"},
		{"settings wrong type", `{"version":1,"settings":"x"}`, "settings", "must be an object"},
		{"account wrong type", `{"version":1,"accounts":{"a":"x"}}`, "accounts.a", "must be an object"},
		{"relative config_dir", `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":".claude"}}}`, "accounts.a.config_dir", "must be an absolute path or start with ~"},
		{"dot-relative config_dir", `{"version":1,"accounts":{"a":{"vendor":"claude","config_dir":"./c"}}}`, "accounts.a.config_dir", "must be an absolute path or start with ~"},
		{"relative codex_home", `{"version":1,"accounts":{"a":{"vendor":"codex","codex_home":"codex"}}}`, "accounts.a.codex_home", "must be an absolute path or start with ~"},
		{"relative key_file", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_file":"keys.txt","key_line":1}}}`, "accounts.a.key_file", "must be an absolute path or start with ~"},
		{"~user key_file", `{"version":1,"accounts":{"a":{"vendor":"opencode-go","key_file":"~bob/keys","key_line":1}}}`, "accounts.a.key_file", "must be an absolute path or start with ~"},
		{"choice wrong type", prof(ok + `,[1]`), "profiles.tester[1]", "must be an object"},
		{"empty profile", `{"version":1,` + acc + `,"profiles":{"tester":[]}}`, "profiles.tester", "must not be empty"},
		{"thinking missing", prof(`{"account":"a","model":"m"}`), "profiles.tester[0].thinking", "required (use null for none)"},
		{"bad day", `{"version":1,"schedules":{"peak":{"days":["mon","funday"],"utc":["01:00-04:00"]}}}`, "schedules.peak.days[1]", `unknown day "funday" (want mon..sun)`},
		{"bad utc", `{"version":1,"schedules":{"peak":{"days":["mon"],"utc":["01:00-04:00","25:00-26:00"]}}}`, "schedules.peak.utc[1]", `range "25:00-26:00": invalid time "25:00" (want HH:MM, 00:00-23:59)`},
		{"empty days", `{"version":1,"schedules":{"peak":{"days":[],"utc":["01:00-04:00"]}}}`, "schedules.peak.days", "must not be empty"},
		{"empty utc", `{"version":1,"schedules":{"peak":{"days":["mon"],"utc":[]}}}`, "schedules.peak.utc", "must not be empty"},
		{"both kinds", prof(ok + `,{"account":"a","model":"m","thinking":null,"skip_during":["peak"],"allow_during":["peak"]}`), "profiles.tester[1]", "use skip_during or allow_during, not both"},
		{"empty allow_during", prof(ok + `,{"account":"a","model":"m","thinking":null,"allow_during":[]}`), "profiles.tester[1].allow_during", "must not be empty"},
		{"unknown allow schedule", prof(`{"account":"a","model":"m","thinking":null,"allow_during":["nope"]}`), "profiles.tester[0].allow_during", `unknown schedule "nope"`},
		{"empty schedule list", `{"version":1,"schedules":{"peak":[]}}`, "schedules.peak", "must not be empty"},
		{"list element empty days", `{"version":1,"schedules":{"peak":[{"days":[],"utc":["01:00-04:00"]}]}}`, "schedules.peak[0].days", "must not be empty"},
		{"list bad utc", `{"version":1,"schedules":{"peak":[{"days":["mon"],"utc":["01:00-04:00"]},{"days":["tue"],"utc":["24:00-01:00"]}]}}`, "schedules.peak[1].utc[0]", `range "24:00-01:00": invalid time "24:00" (want HH:MM, 00:00-23:59)`},
		{"empty object", `{"version":1,"schedules":{"peak":{}}}`, "schedules.peak.days", "must not be empty"},
		{"default_cap out of range", `{"version":1,"settings":{"default_cap":101}}`, "settings.default_cap", "must be between 0 and 100"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.doc), "c.json", "/h")
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v, want *ConfigError", err)
			}
			if ce.Field != c.field {
				t.Errorf("Field = %q, want %q (msg %q)", ce.Field, c.field, ce.Msg)
			}
			if c.msg != "" && ce.Msg != c.msg {
				t.Errorf("Msg = %q, want %q", ce.Msg, c.msg)
			}
			if ce.Path != "c.json" {
				t.Errorf("Path = %q", ce.Path)
			}
		})
	}
}

func TestAccountPathsAbsoluteOrHome(t *testing.T) {
	doc := `{"version":1,"accounts":{
		"a":{"vendor":"claude","config_dir":"~"},
		"b":{"vendor":"codex","codex_home":"~/.codex"},
		"c":{"vendor":"opencode-go","key_file":"/k/keys","key_line":1}}}`
	cfg, err := Parse([]byte(doc), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{cfg.Accounts["a"].ConfigDir, cfg.Accounts["b"].CodexHome, cfg.Accounts["c"].KeyFile}; strings.Join(got, ",") != "/h,/h/.codex,/k/keys" {
		t.Fatalf("paths = %q", got)
	}
}

func TestConfigErrorString(t *testing.T) {
	cases := []struct {
		e    ConfigError
		want string
	}{
		{ConfigError{"p.json", "a.b", "bad"}, "config p.json: a.b: bad"},
		{ConfigError{"p.json", "", "bad"}, "config p.json: bad"},
		{ConfigError{"", "a.b", "bad"}, "config: a.b: bad"},
		{ConfigError{"", "", "bad"}, "config: bad"},
	}
	for _, c := range cases {
		if got := c.e.Error(); got != c.want {
			t.Errorf("%+v: Error() = %q, want %q", c.e, got, c.want)
		}
	}
}

func TestCapElements(t *testing.T) {
	const field = "profiles.p[0].cap[0]"
	parse := func(capJSON string) (*Config, error) {
		doc := strings.Replace(minimal, `"thinking":null`, `"thinking":null,"cap":`+capJSON, 1)
		return Parse([]byte(doc), "c.json", "/h")
	}
	cfg, err := parse(`[90, "pace+10", "default", 12.5]`)
	if err != nil {
		t.Fatal(err)
	}
	want := []CapElem{{CapFixed, 90}, {CapPace, 10}, {CapDefault, 0}, {CapFixed, 12.5}}
	if got := cfg.Profiles["p"][0].Cap; !reflect.DeepEqual(got, want) {
		t.Fatalf("Cap = %v, want %v", got, want)
	}
	if got := fmt.Sprint(want[0], want[1], want[2], want[3]); got != "90 pace+10 default 12.5" {
		t.Errorf("String() = %q", got)
	}
	refusals := []struct{ raw, msg string }{
		{`["pace+51"]`, `"pace+51": N must be -50–50`},
		{`["pace-51"]`, `"pace-51": N must be -50–50`},
		{`["pace-2.5"]`, `"pace-2.5": N must be a whole number`},
		{`["pace+1.5"]`, `"pace+1.5": N must be a whole number`},
		{`["pace\u221210"]`, `must be a number, "pace+N", "pace-N" or "default"`},
		{`["pace+-5"]`, `must be a number, "pace+N", "pace-N" or "default"`},
		{`["pace--5"]`, `must be a number, "pace+N", "pace-N" or "default"`},
		{`["pace-"]`, `must be a number, "pace+N", "pace-N" or "default"`},
		{`["x"]`, `must be a number, "pace+N", "pace-N" or "default"`},
		{`[120]`, `must be between 0 and 100`},
		{`[null]`, `must be a number`},
	}
	signed, err := parse(`["pace-10","pace-50","pace+0","pace-0","pace+2"]`)
	if err != nil {
		t.Fatal(err)
	}
	wantSigned := []CapElem{{CapPace, -10}, {CapPace, -50}, {CapPace, 0}, {CapPace, 0}, {CapPace, 2}}
	got := signed.Profiles["p"][0].Cap
	if !reflect.DeepEqual(got, wantSigned) {
		t.Fatalf("signed Cap = %v, want %v", got, wantSigned)
	}
	if s := fmt.Sprint(got[0], got[1], got[2], got[3], got[4]); s != "pace-10 pace-50 pace+0 pace+0 pace+2" {
		t.Errorf("signed String() = %q", s)
	}
	doc, err := ParseDoc([]byte(strings.Replace(minimal, `"thinking":null`, `"thinking":null,"cap":["pace-0","pace-10"]`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	enc := string(doc.Encode())
	if !strings.Contains(enc, `"pace+0"`) || !strings.Contains(enc, `"pace-10"`) || strings.Contains(enc, "pace-0") {
		t.Errorf("Encode = %s, want pace+0 and pace-10", enc)
	}
	for _, c := range refusals {
		_, err := parse(c.raw)
		var ce *ConfigError
		if !errors.As(err, &ce) {
			t.Errorf("%s: err = %v, want *ConfigError", c.raw, err)
			continue
		}
		if ce.Field != field || ce.Msg != c.msg {
			t.Errorf("%s: got %q: %q, want %q: %q", c.raw, ce.Field, ce.Msg, field, c.msg)
		}
	}
}

func TestReservedAccountName(t *testing.T) {
	doc := `{"version":1,"accounts":{"models":{"vendor":"claude","config_dir":"/c"}}}`
	_, err := Parse([]byte(doc), "c.json", "/h")
	var ce *ConfigError
	if !errors.As(err, &ce) || ce.Field != "accounts.models" || ce.Msg != "models is a reserved account name" {
		t.Fatalf("err = %v", err)
	}
}

func TestScheduleForms(t *testing.T) {
	const doc = `{"version":1,"schedules":{
	  "one":{"days":["mon"],"utc":["22:00-24:00"]},
	  "many":[{"days":["sat"],"utc":["08:00-12:00"]},{"days":["sun"],"utc":["09:00-11:00"]}],
	  "none":{"days":[],"utc":[]}}}`
	cfg, err := Parse([]byte(doc), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(cfg.Schedules["many"].Rules); n != 2 {
		t.Errorf("many has %d rules, want 2", n)
	}
	if cfg.Schedules["one"].Rules[0].Ranges[0] != (MinuteRange{Start: 1320, End: 1440}) {
		t.Errorf("one = %+v", cfg.Schedules["one"])
	}
	if cfg.Schedules["none"].Matches(at(t, "2026-10-22T07:30:00Z")) {
		t.Error("an empty schedule matched")
	}
}

func TestConfigAcceptsWholeDay(t *testing.T) {
	cfg, err := Parse([]byte(`{"version":1,"schedules":{"d":{"days":["mon"],"utc":["00:00-24:00"]}}}`), "c.json", "/h")
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Schedules["d"]
	if !s.Matches(at(t, "2026-10-19T00:00:00Z")) || !s.Matches(at(t, "2026-10-19T23:59:00Z")) || s.Matches(at(t, "2026-10-20T00:00:00Z")) {
		t.Error("whole-day Monday must cover 00:00 and 23:59 but not Tuesday 00:00")
	}
}

const groupSetup = `"accounts":{"a":{"vendor":"claude","config_dir":"/c"},"b":{"vendor":"claude","config_dir":"/d"}},` +
	`"schedules":{"peak":{"days":["mon"],"utc":["01:00-04:00"]}}`

const (
	memberA = `{"account":"a","model":"m","thinking":null}`
	memberB = `{"account":"b","model":"m","thinking":null}`
)

// groupProfile is a valid config whose profile "tester" holds items.
func groupProfile(items string) string {
	return `{"version":1,` + groupSetup + `,"profiles":{"tester":[` + items + `]}}`
}

// groupConfig is a group (head, then members a and b) followed by a plain choice.
func groupConfig(head string) string {
	return groupProfile(`{` + head + `,"choices":[` + memberA + `,` + memberB + `]},` + memberA)
}

func TestValidateGroupErrors(t *testing.T) {
	group := func(members ...string) string {
		return `{"load_balance":"random","choices":[` + strings.Join(members, ",") + `]}`
	}
	cases := []struct{ name, doc, field, msg string }{
		{"unknown algorithm", groupConfig(`"load_balance":"weighted"`), "profiles.tester[0].load_balance", `unknown algorithm "weighted" (known: most_left_per_hour, random)`},
		{"load_balance missing", groupProfile(`{"choices":[` + memberA + `,` + memberB + `]}`), "profiles.tester[0].load_balance", "required"},
		{"member unknown account", groupProfile(group(memberA, `{"account":"zz","model":"m","thinking":null}`)), "profiles.tester[0].choices[1].account", `unknown account "zz"`},
		{"member unknown schedule", groupProfile(memberA + `,` + group(memberA, `{"account":"b","model":"m","thinking":null,"skip_during":["nope"]}`)), "profiles.tester[1].choices[1].skip_during", `unknown schedule "nope"`},
		{"plain after group keeps file index", groupProfile(group(memberA, memberB) + `,{"account":"a","model":""}`), "profiles.tester[1].thinking", "required (use null for none)"},
		{"plain after group, validate path", groupProfile(group(memberA, memberB) + `,{"account":"zz","model":"m","thinking":null}`), "profiles.tester[1].account", `unknown account "zz"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.doc), "c.json", "/h")
			var ce *ConfigError
			if !errors.As(err, &ce) || ce.Field != c.field || ce.Msg != c.msg {
				t.Errorf("err = %v, want %s: %s", err, c.field, c.msg)
			}
		})
	}
	cfg, err := Parse([]byte(groupConfig(`"load_balance":"random"`)), "c.json", "/h")
	if err != nil {
		t.Fatalf("the valid control does not parse: %v", err)
	}
	var got []string
	for _, c := range cfg.Profiles["tester"] {
		got = append(got, fmt.Sprintf("%s/%d/%s", c.Account, c.Group, c.LoadBalance))
	}
	if want := []string{"a/1/random", "b/1/random", "a/0/"}; !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %q, want %q", got, want)
	}
	cfg, err = Parse([]byte(groupConfig(`"load_balance":"most_left_per_hour"`)), "c.json", "/h")
	if err != nil {
		t.Fatalf("most_left_per_hour was refused: %v", err)
	}
	if lb := cfg.Profiles["tester"][0].LoadBalance; lb != "most_left_per_hour" {
		t.Errorf("LoadBalance = %q, want most_left_per_hour", lb)
	}
}

func TestLoginExpiryWarningSetting(t *testing.T) {
	withSettings := func(s string) string {
		return strings.Replace(minimal, `"accounts"`, `"settings":{`+s+`},"accounts"`, 1)
	}
	cases := []struct {
		name, settings string
		want           time.Duration
	}{
		{"default 7 days", ``, 7 * 24 * time.Hour},
		{"explicit 0 turns it off", `"login_expiry_warning_days":0`, 0},
		{"explicit 3", `"login_expiry_warning_days":3`, 3 * 24 * time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Parse([]byte(withSettings(c.settings)), "c.json", "/h")
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Settings.LoginExpiryWarning; got != c.want {
				t.Errorf("LoginExpiryWarning = %v, want %v", got, c.want)
			}
		})
	}
	_, err := Parse([]byte(withSettings(`"login_expiry_warning_days":-1`)), "c.json", "/h")
	var ce *ConfigError
	if !errors.As(err, &ce) || ce.Field != "settings.login_expiry_warning_days" || ce.Msg != "must not be negative" {
		t.Errorf("negative: err = %v, want settings.login_expiry_warning_days: must not be negative", err)
	}
}
