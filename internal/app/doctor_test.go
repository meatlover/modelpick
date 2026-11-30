package app_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/meatlover/modelpick/internal/adapter"
	"github.com/meatlover/modelpick/internal/app"
	"github.com/meatlover/modelpick/internal/app/apptest"
)

const (
	codexA  = `{"account":"codex-main","model":"gpt-6.1-sol","thinking":"high"`
	claudeA = `{"account":"claude-main","model":"claude-opus-5-5","thinking":null`
	mon     = `{"days":["mon"],"utc":["00:00-12:00"]}`
	monWide = `{"days":["mon","tue"],"utc":["00:00-24:00"]}`
	tue     = `{"days":["tue"],"utc":["00:00-12:00"]}`
)

// docConfig builds a config with codex-main and claude-main (both healthy
// under DoctorFakes), the given schedules object body and profile p.
func docConfig(schedules string, choices ...string) string {
	return `{"version":1,"settings":{"default_cap":95},"accounts":{
 "claude-main":{"vendor":"claude","config_dir":"~/.claude"},
 "codex-main":{"vendor":"codex","codex_home":"~/.codex"}},
 "schedules":{` + schedules + `},
 "profiles":{"p":[` + strings.Join(choices, ",") + `]}}`
}

func runDoctor(t *testing.T, cfgJSON string) []app.Finding {
	t.Helper()
	claude, codex := apptest.DoctorFakes()
	return runDoctorWith(t, cfgJSON, claude, codex, &app.CheckCache{})
}

func runDoctorWith(t *testing.T, cfgJSON string, claude, codex *apptest.Fake, cache *app.CheckCache) []app.Finding {
	t.Helper()
	d := apptest.NewDeps(t, cfgJSON, claude, codex)
	cfg, err := app.LoadConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	return app.Doctor(cfg, d, cache)
}

// choice closes a choice object, adding extra fields when there are any.
func choice(base, extra string) string {
	if extra == "" {
		return base + "}"
	}
	return base + "," + extra + "}"
}

func never(i, j string) app.Finding {
	return app.Finding{Severity: "warning", Subject: "profile p, choice " + i,
		Message: "never picked, choice " + j + " always wins first"}
}

func TestDoctorStable(t *testing.T) {
	cfg := docConfig(`"s":{"days":[],"utc":[]}`, codexA+`}`, codexA+`,"cap":[90]}`,
		strings.Replace(claudeA, "null", `"nope"`, 1)+`}`)
	a, b := runDoctor(t, cfg), runDoctor(t, cfg)
	if len(a) < 3 || !reflect.DeepEqual(a, b) {
		t.Fatalf("runs differ or too few findings:\n%v\n%v", a, b)
	}
	for i := 1; i < len(a); i++ {
		x, y := a[i-1], a[i]
		if x.Severity == "warning" && y.Severity == "error" {
			t.Errorf("errors must sort before warnings: %v", a)
		}
	}
}

func TestNoUncappedWarningGone(t *testing.T) {
	got := runDoctor(t, docConfig("", codexA+`,"cap":[90]}`, claudeA+`,"cap":[90,90]}`))
	if len(got) != 0 {
		t.Fatalf("want no findings for an all-capped profile, got %v", got)
	}
}

func TestScheduleEmptyWarning(t *testing.T) {
	got := runDoctor(t, docConfig(`"s":{"days":[],"utc":[]},"t":`+mon, codexA+`,"cap":[90]}`))
	want := []app.Finding{{Severity: "warning", Subject: "schedule s", Message: "empty"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNeverPickedUncapped(t *testing.T) {
	sch := `"mon":` + mon + `,"tue":` + tue + `,"wide":` + monWide
	cases := []struct {
		name    string
		choices []string
		want    []app.Finding
	}{
		{"uncapped first", []string{codexA + `}`, claudeA + `}`}, []app.Finding{never("2", "1")}},
		{"capped first", []string{codexA + `,"cap":[90]}`, claudeA + `}`}, nil},
		{"skip leaves minutes the later may run",
			[]string{codexA + `,"skip_during":["mon"]}`, claudeA + `}`}, nil},
		{"later is skipped where the first is not",
			[]string{codexA + `}`, claudeA + `,"skip_during":["mon"]}`}, []app.Finding{never("2", "1")}},
		{"disjoint allow windows",
			[]string{codexA + `,"skip_during":["tue"]}`, claudeA + `,"allow_during":["tue"]}`}, nil},
		{"first skips what the later allows is not enough",
			[]string{codexA + `,"skip_during":["mon"]}`, claudeA + `,"allow_during":["tue"]}`}, []app.Finding{never("2", "1")}},
		{"third blames the lowest j",
			[]string{codexA + `}`, claudeA + `}`, codexA + `}`},
			[]app.Finding{never("2", "1"), never("3", "1")}},
	}
	for _, c := range cases {
		got := onlyNever(runDoctor(t, docConfig(sch, c.choices...)))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// onlyNever keeps the never-picked findings, so cases stay independent of the
// duplicate-model findings of other checks.
func onlyNever(fs []app.Finding) []app.Finding {
	var out []app.Finding
	for _, f := range fs {
		if strings.HasPrefix(f.Message, "never picked") {
			out = append(out, f)
		}
	}
	return out
}

func TestNeverPickedSameModel(t *testing.T) {
	cases := []struct {
		name string
		j, i string
		want bool
	}{
		{"looser first", `"cap":[90]`, `"cap":[80]`, true},
		{"equal duplicates", `"cap":[90]`, `"cap":[90]`, true},
		{"tighter first", `"cap":[80]`, `"cap":[90]`, false},
		{"pace by N, larger first", `"cap":["pace+10"]`, `"cap":["pace+5"]`, true},
		{"pace by N, smaller first", `"cap":["pace+5"]`, `"cap":["pace+10"]`, false},
		{"fixed vs pace not compared", `"cap":[99]`, `"cap":["pace+5"]`, false},
		{"pace vs fixed not compared", `"cap":["pace+50"]`, `"cap":[10]`, false},
		{"mix at a later position", `"cap":[90,99]`, `"cap":[80,"pace+5"]`, false},
		{"default resolves to default_cap", `"cap":["default"]`, `"cap":[90]`, true},
		{"missing position is default_cap", `"cap":[90]`, `"cap":[90,96]`, false},
		{"missing position, looser", `"cap":[90]`, `"cap":[90,90]`, true},
		{"later uncapped", `"cap":[90]`, ``, false},
	}
	for _, c := range cases {
		got := onlyNever(runDoctor(t, docConfig("", choice(codexA, c.j), choice(codexA, c.i))))
		if (len(got) == 1) != c.want || (c.want && !reflect.DeepEqual(got, []app.Finding{never("2", "1")})) {
			t.Errorf("%s: got %v, want warning=%v", c.name, got, c.want)
		}
	}
}

func TestNeverPickedSameModelNeedsSameAccountAndModel(t *testing.T) {
	got := onlyNever(runDoctor(t, docConfig("", codexA+`,"cap":[90]}`, claudeA+`,"cap":[80]}`)))
	if len(got) != 0 {
		t.Fatalf("different accounts: got %v", got)
	}
}

func TestNeverPickedAllowDuring(t *testing.T) {
	sch := `"mon":` + mon + `,"tue":` + tue + `,"wide":` + monWide
	cases := []struct {
		name    string
		j, i    string
		warning bool
	}{
		{"later allow inside first allow", `"allow_during":["wide"]`, `"allow_during":["mon"]`, true},
		{"later allow wider than first", `"allow_during":["mon"]`, `"allow_during":["wide"]`, false},
		{"first narrow, later unrestricted", `"allow_during":["mon"]`, ``, false},
		{"first unrestricted, later allow", ``, `"allow_during":["mon"]`, true},
		{"two allows union", `"allow_during":["mon","tue"]`, `"allow_during":["wide"]`, false},
		{"union covers later", `"allow_during":["mon","tue","wide"]`, `"allow_during":["tue"]`, true},
	}
	for _, c := range cases {
		got := onlyNever(runDoctor(t, docConfig(sch, choice(codexA, c.j), choice(claudeA, c.i))))
		if (len(got) == 1) != c.warning {
			t.Errorf("%s: got %v, want warning=%v", c.name, got, c.warning)
		}
	}
}

func TestCheckCacheReused(t *testing.T) {
	cfg := docConfig("", codexA+`,"cap":[90]}`, claudeA+`,"cap":[90]}`)
	claude, codex := apptest.DoctorFakes()
	cache := &app.CheckCache{}
	runDoctorWith(t, cfg, claude, codex, cache)
	runDoctorWith(t, cfg, claude, codex, cache)
	if codex.CheckCalls["codex-main"] != 1 || claude.CheckCalls["claude-main"] != 1 {
		t.Fatalf("Check calls after two runs: codex %d, claude %d, want 1 each",
			codex.CheckCalls["codex-main"], claude.CheckCalls["claude-main"])
	}
	cache.Forget("codex-main")
	runDoctorWith(t, cfg, claude, codex, cache)
	if codex.CheckCalls["codex-main"] != 2 || claude.CheckCalls["claude-main"] != 1 {
		t.Fatalf("after Forget: codex %d (want 2), claude %d (want 1)",
			codex.CheckCalls["codex-main"], claude.CheckCalls["claude-main"])
	}
}

func TestDoctorSubjects(t *testing.T) {
	cfg := docConfig("", codexA+`,"cap":[90]}`, strings.Replace(claudeA, "null", `"ultra"`, 1)+`}`)
	got := runDoctor(t, cfg)
	if len(got) != 1 || got[0].Severity != "error" || got[0].Subject != "profile p, choice 2" ||
		!strings.HasPrefix(got[0].Message, `thinking "ultra" not supported by claude-opus-5-5`) {
		t.Fatalf("got %v", got)
	}
}

func TestNeverPickedSignedPace(t *testing.T) {
	cases := []struct {
		name    string
		choices []string
		want    []app.Finding
	}{
		{"pace+5 shadows pace-10", []string{claudeA + `,"cap":["pace+5"]}`, claudeA + `,"cap":["pace-10"]}`}, []app.Finding{never("2", "1")}},
		{"reversed", []string{claudeA + `,"cap":["pace-10"]}`, claudeA + `,"cap":["pace+5"]}`}, nil},
	}
	for _, c := range cases {
		got := onlyNever(runDoctor(t, docConfig("", c.choices...)))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestConfigFindingForPaceOutOfRange(t *testing.T) {
	d := apptest.NewDeps(t, docConfig("", codexA+`,"cap":["pace+51"]}`))
	_, err := app.LoadConfig(d)
	if err == nil {
		t.Fatal("pace+51 must not parse")
	}
	f := app.ConfigFinding(err)
	if f.Severity != "error" || f.Subject != "config" || f.Message != err.Error() {
		t.Fatalf("got %+v", f)
	}
}

// goConfig has n opencode-go accounts go-1..go-n and one profile using go-1.
func goConfig(n int) string {
	var accts []string
	for i := 1; i <= n; i++ {
		accts = append(accts, fmt.Sprintf(`"go-%d":{"vendor":"opencode-go","key_file":"~/.ssh/k","key_line":%d}`, i, i))
	}
	return `{"version":1,"accounts":{` + strings.Join(accts, ",") + `},
 "profiles":{"p":[{"account":"go-1","model":"m","thinking":null}]}}`
}

func goFindings(t *testing.T, n int, checks map[string]string) []app.Finding {
	t.Helper()
	fake := apptest.NewFake("opencode-go")
	for name, msg := range checks {
		fake.Checks[name] = []adapter.Finding{{Severity: adapter.SeverityError, Account: name, Message: msg}}
	}
	d := apptest.NewDeps(t, goConfig(n), fake)
	cfg, err := app.LoadConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	return app.Doctor(cfg, d, nil)
}

func TestDoctorGroupsMissingTool(t *testing.T) {
	msg := "opencode not found on PATH"
	got := goFindings(t, 3, map[string]string{"go-1": msg, "go-2": msg, "go-3": msg})
	want := []app.Finding{{Severity: "error", Subject: "go-1, go-2, go-3", Message: msg,
		Accounts: []string{"go-1", "go-2", "go-3"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %+v, want %+v", got, want)
	}
}

func TestDoctorKeepsListingWarningWhenToolPresent(t *testing.T) {
	got := goFindings(t, 2, nil)
	if len(got) != 2 {
		t.Fatalf("findings = %+v, want 2 listing warnings", got)
	}
	for i, f := range got {
		if f.Accounts != nil || f.Subject != fmt.Sprintf("go-%d", i+1) ||
			!strings.HasPrefix(f.Message, "cannot list models, thinking values not checked: ") {
			t.Errorf("finding %d = %+v", i, f)
		}
	}
}

func TestDoctorDoesNotGroupDifferentMessages(t *testing.T) {
	got := goFindings(t, 2, map[string]string{"go-1": "no credential: /a", "go-2": "no credential: /b"})
	want := []app.Finding{
		{Severity: "error", Subject: "go-1", Message: "no credential: /a"},
		{Severity: "error", Subject: "go-2", Message: "no credential: /b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %+v, want %+v", got, want)
	}
}

func TestDoctorSingleAccountNotGrouped(t *testing.T) {
	got := goFindings(t, 1, map[string]string{"go-1": "opencode not found on PATH"})
	want := []app.Finding{{Severity: "error", Subject: "go-1", Message: "opencode not found on PATH"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %+v, want %+v", got, want)
	}
}

// storedDoctor runs Doctor on the healthy docConfig with codex-main's state
// file set to stored (the fake clock is 2026-10-22T12:00:00Z).
func storedDoctor(t *testing.T, stored string, claude, codex *apptest.Fake) []app.Finding {
	t.Helper()
	d := apptest.NewDeps(t, docConfig("", codexA+`}`), claude, codex)
	apptest.WriteStored(t, d, "codex-main", stored)
	cfg, err := app.LoadConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	return app.Doctor(cfg, d, nil)
}

const (
	reading1100 = `"last_good":{"taken_at":"2026-10-22T11:00:00Z","windows":[]}`
	reading1155 = `"last_good":{"taken_at":"2026-10-22T11:55:00Z","windows":[]}`
	failed503   = `"last_attempt":"2026-10-22T11:50:00Z","last_error":"usage endpoint returned HTTP 503"`
	failedWarn  = "last usage reading failed: usage endpoint returned HTTP 503"
)

func TestDoctorReportsLastFailedReading(t *testing.T) {
	claude, codex := apptest.DoctorFakes()
	got := storedDoctor(t, `{`+reading1100+`,`+failed503+`}`, claude, codex)
	want := []app.Finding{{Severity: "warning", Subject: "codex-main", Message: failedWarn}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %+v, want %+v", got, want)
	}
}

func TestDoctorFailedReadingClearsAfterSuccess(t *testing.T) {
	claude, codex := apptest.DoctorFakes()
	got := storedDoctor(t, `{`+reading1155+`,`+failed503+`}`, claude, codex)
	if len(got) != 0 {
		t.Fatalf("findings = %+v, want none", got)
	}
}

func TestDoctorRateLimitedNotReported(t *testing.T) {
	claude, codex := apptest.DoctorFakes()
	got := storedDoctor(t, `{`+reading1100+`,`+failed503+`,"retry_until":"2026-10-22T12:30:00Z"}`, claude, codex)
	if len(got) != 0 {
		t.Fatalf("findings = %+v, want none", got)
	}
}

func TestDoctorFailedReadingSkippedWhenCheckReportsCause(t *testing.T) {
	claude, codex := apptest.DoctorFakes()
	codex.Checks["codex-main"] = []adapter.Finding{{Severity: adapter.SeverityError, Message: "no credential: /x"}}
	got := storedDoctor(t, `{`+reading1100+`,`+failed503+`}`, claude, codex)
	want := []app.Finding{{Severity: "error", Subject: "codex-main", Message: "no credential: /x"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %+v, want %+v", got, want)
	}
}

// grp is a random load balancing group of the given member objects.
func grp(members ...string) string {
	return `{"load_balance":"random","choices":[` + strings.Join(members, ",") + `]}`
}

func neverAt(subject, j string) app.Finding {
	return app.Finding{Severity: "warning", Subject: "profile p, choice " + subject,
		Message: "never picked, choice " + j + " always wins first"}
}

func TestNeverPickedAfterGroupWithUncappedMember(t *testing.T) {
	type tc struct {
		name    string
		choices []string
		want    []app.Finding
	}
	cases := []tc{
		{"uncapped member covers a later plain choice",
			[]string{grp(codexA+`,"cap":[90]}`, claudeA+`}`), codexA + `,"cap":[50]}`},
			[]app.Finding{neverAt("2", "1")}},
		{"capped members do not",
			[]string{grp(codexA+`,"cap":[90]}`, claudeA+`,"cap":[90]}`), codexA + `,"cap":[95]}`}, nil},
		{"a later group is named once, by its position",
			[]string{claudeA + `}`, grp(codexA+`,"cap":[80]}`, codexA+`,"cap":[70]}`)},
			[]app.Finding{neverAt("2", "1")}},
		{"a later group with one uncovered member is not",
			[]string{codexA + `,"cap":[90]}`, grp(codexA+`,"cap":[80]}`, claudeA+`,"cap":[80]}`)}, nil},
	}
	for _, c := range cases {
		got := onlyNever(runDoctor(t, docConfig("", c.choices...)))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNeverPickedGroupMemberSkipsPeak(t *testing.T) {
	sch := `"mon":` + mon
	skip := func(base string) string { return choice(base, `"skip_during":["mon"]`) }
	got := onlyNever(runDoctor(t, docConfig(sch,
		grp(skip(codexA+`,"cap":[90]`), skip(claudeA)), codexA+`,"cap":[50]}`)))
	if len(got) != 0 {
		t.Fatalf("the uncapped member is idle on mon, the later choice runs then: got %v", got)
	}
	got = onlyNever(runDoctor(t, docConfig(sch,
		grp(skip(codexA+`,"cap":[90]`), skip(claudeA)), skip(codexA+`,"cap":[50]`))))
	if want := []app.Finding{neverAt("2", "1")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("control: got %v, want %v", got, want)
	}
}

func TestNeverPickedSameAccountCaseKept(t *testing.T) {
	plain := []string{codexA + `,"cap":[90]}`, codexA + `,"cap":[80]}`}
	got := onlyNever(runDoctor(t, docConfig("", plain...)))
	if want := []app.Finding{never("2", "1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("plain: got %v, want %v", got, want)
	}
	got = onlyNever(runDoctor(t, docConfig("",
		grp(codexA+`,"cap":[50]}`, claudeA+`,"cap":[50]}`), plain[0], plain[1])))
	if want := []app.Finding{neverAt("3", "2")}; !reflect.DeepEqual(got, want) {
		t.Errorf("after a group: got %v, want %v", got, want)
	}
}

func TestIdenticalMembersWarn(t *testing.T) {
	got := runDoctor(t, docConfig("",
		grp(codexA+`,"cap":[90]}`, claudeA+`,"cap":[90]}`, codexA+`,"cap":[90]}`)))
	want := []app.Finding{{Severity: "warning", Subject: "profile p, choice 1c",
		Message: "same as choice 1a; doubles its chance in the load balancing group"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	got = runDoctor(t, docConfig("",
		grp(codexA+`,"cap":[90]}`, strings.Replace(codexA, `"high"`, `"low"`, 1)+`,"cap":[90]}`)))
	if len(got) != 0 {
		t.Fatalf("different thinking is not identical: got %v", got)
	}
}

// In a most_left_per_hour group identical members score the same and ties
// go to file order, so the later one adds no chance: it is picked only when
// the earlier is skipped.
func TestIdenticalMembersWarnMostLeftPerHour(t *testing.T) {
	g := grp(codexA+`,"cap":[90]}`, claudeA+`,"cap":[90]}`, codexA+`,"cap":[90]}`)
	got := runDoctor(t, docConfig("", strings.Replace(g, `"random"`, `"most_left_per_hour"`, 1)))
	want := []app.Finding{{Severity: "warning", Subject: "profile p, choice 1c",
		Message: "same as choice 1a; picked only when 1a is skipped"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDoctorSubjectsUseLabels(t *testing.T) {
	bad := strings.Replace(claudeA, "null", `"nope"`, 1) + `,"cap":[90]}`
	got := runDoctor(t, docConfig("", codexA+`,"cap":[90]}`, grp(codexA+`,"cap":[90]}`, bad), codexA+`,"cap":[70]}`))
	var subjects []string
	for _, f := range got {
		if f.Severity == "error" {
			subjects = append(subjects, f.Subject)
		}
	}
	if want := []string{"profile p, choice 2b"}; !reflect.DeepEqual(subjects, want) {
		t.Fatalf("error subjects = %q, want %q (all: %v)", subjects, want, got)
	}
}

// A choice that can never run (allow_during naming only empty schedules) is
// covered only by a position with a member that outranks it: an empty run time
// alone does not make it lose to anything.
func TestNeverPickedChoiceThatNeverRuns(t *testing.T) {
	sch := `"s":{"days":[],"utc":[]}`
	got := onlyNever(runDoctor(t, docConfig(sch, codexA+`,"cap":[90]}`, claudeA+`,"cap":[90],"allow_during":["s"]}`)))
	if len(got) != 0 {
		t.Errorf("nothing outranks choice 2: got %v", got)
	}
	got = onlyNever(runDoctor(t, docConfig(sch, codexA+`}`, claudeA+`,"cap":[90],"allow_during":["s"]}`)))
	if want := []app.Finding{never("2", "1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("an uncapped choice 1 outranks it: got %v, want %v", got, want)
	}
}

// Two members that each skip a different day jointly run every minute: the
// group covers a later choice that neither member covers alone.
func TestNeverPickedGroupMembersUnionCovers(t *testing.T) {
	sch := `"mon":` + mon + `,"tue":` + tue
	later := codexA + `,"cap":[50]}`
	a, b := choice(codexA, `"skip_during":["mon"]`), choice(claudeA, `"skip_during":["tue"]`)
	got := onlyNever(runDoctor(t, docConfig(sch, grp(a, b), later)))
	if want := []app.Finding{neverAt("2", "1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("together: got %v, want %v", got, want)
	}
	capped := func(base, skip string) string { return choice(base, `"cap":[90],"skip_during":["`+skip+`"]`) }
	for name, g := range map[string]string{
		"only the mon-skipping member outranks": grp(a, capped(claudeA, "tue")),
		"only the tue-skipping member outranks": grp(capped(claudeA, "mon"), b),
	} {
		if got := onlyNever(runDoctor(t, docConfig(sch, g, later))); len(got) != 0 {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// loginExpiryFindings runs doctor on a healthy config where claude-main's
// refresh token expires at expires (zero = unknown), with extra settings.
func loginExpiryFindings(t *testing.T, settings string, expires time.Time) []app.Finding {
	t.Helper()
	cfg := strings.Replace(docConfig("", claudeA+`,"cap":[90]}`), `"settings":{"default_cap":95}`, `"settings":{`+settings+`}`, 1)
	claude, codex := apptest.DoctorFakes()
	if !expires.IsZero() {
		claude.LoginExpires["claude-main"] = expires
	}
	return runDoctorWith(t, cfg, claude, codex, &app.CheckCache{})
}

func TestDoctorLoginExpiry(t *testing.T) {
	const days = 24 * time.Hour
	cases := []struct {
		name     string
		settings string
		expires  time.Time
		want     []app.Finding
	}{
		{"1 hour left, default 7 day window", `"default_cap":95`, apptest.Now.Add(time.Hour), nil},
		{"1 day left, default 7 day window", `"default_cap":95`, apptest.Now.Add(days), nil},
		{"6 days left, default 7 day window", `"default_cap":95`, apptest.Now.Add(6 * days), nil},
		{"8 days left, default 7 day window", `"default_cap":95`, apptest.Now.Add(8 * days), nil},
		{"expired", `"default_cap":95`, apptest.Now.Add(-time.Hour), []app.Finding{{
			Severity: "error", Subject: "claude-main",
			Message: "login expired 2026-10-22 11:00Z; renewal fails until you log in again in Claude Code with this account"}}},
		{"expires right now", `"default_cap":95`, apptest.Now, []app.Finding{{
			Severity: "error", Subject: "claude-main",
			Message: "login expired 2026-10-22 12:00Z; renewal fails until you log in again in Claude Code with this account"}}},
		{"off: expired", `"default_cap":95,"login_expiry_warning_days":0`, apptest.Now.Add(-time.Hour), nil},
		{"off: soon", `"default_cap":95,"login_expiry_warning_days":0`, apptest.Now.Add(days), nil},
		{"positive window does not warn soon", `"default_cap":95,"login_expiry_warning_days":2`, apptest.Now.Add(3 * days), nil},
		{"unknown expiry", `"default_cap":95`, time.Time{}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := loginExpiryFindings(t, c.settings, c.expires); !reflect.DeepEqual(got, c.want) {
				t.Errorf("findings = %+v, want %+v", got, c.want)
			}
		})
	}
}

// The expired message is the same however long after the expiry doctor runs:
// the UI compares findings by subject and message.
func TestDoctorLoginExpiryMessageIsClockFree(t *testing.T) {
	exp := apptest.Now.Add(-24 * time.Hour)
	a := loginExpiryFindings(t, `"default_cap":95`, exp)
	d := apptest.Now.Add(24 * time.Hour) // a day later: expired by two days
	cfg := docConfig("", claudeA+`,"cap":[90]}`)
	claude, codex := apptest.DoctorFakes()
	claude.LoginExpires["claude-main"] = exp
	deps := apptest.NewDeps(t, cfg, claude, codex)
	deps.Now = func() time.Time { return d }
	c, err := app.LoadConfig(deps)
	if err != nil {
		t.Fatal(err)
	}
	b := app.Doctor(c, deps, &app.CheckCache{})
	if len(a) != 1 || !reflect.DeepEqual(a, b) {
		t.Fatalf("findings differ between clocks:\n%+v\n%+v", a, b)
	}
}

// An expired login is machine state: it never stops a config edit, and the
// cached expiry is read once per Check.
func TestDoctorLoginExpiryCachedAndForgotten(t *testing.T) {
	claude, codex := apptest.DoctorFakes()
	claude.LoginExpires["claude-main"] = apptest.Now.Add(-time.Hour)
	cache := &app.CheckCache{}
	cfg := docConfig("", claudeA+`,"cap":[90]}`)
	for i := 0; i < 3; i++ {
		if got := runDoctorWith(t, cfg, claude, codex, cache); len(got) != 1 || got[0].Severity != "error" {
			t.Fatalf("run %d: %+v", i, got)
		}
	}
	if n := claude.CredCalls["claude-main"]; n != 1 {
		t.Errorf("Credential called %d times over 3 doctor runs, want 1 (cached)", n)
	}
	claude.LoginExpires["claude-main"] = time.Time{}
	cache.ForgetChecks()
	if got := runDoctorWith(t, cfg, claude, codex, cache); len(got) != 0 {
		t.Errorf("after ForgetChecks the new (unknown) expiry should apply, got %+v", got)
	}
}

// ceilingConfig is docConfig with claude-main given max_used 95.
func ceilingConfig(choices ...string) string {
	return strings.Replace(docConfig("", choices...), `"config_dir":"~/.claude"}`, `"config_dir":"~/.claude","max_used":95}`, 1)
}

// With a ceiling, an uncapped choice is held to max_used and a fixed cap at
// or above it covers any cap: a pace choice under the ceiling does not
// cover a later fixed or uncapped choice, but a choice
// whose every position is at the ceiling covers anything of its account
// and model; an uncapped choice no longer covers another account.
func TestNeverPickedMaxUsed(t *testing.T) {
	cases := []struct {
		name    string
		choices []string
		want    []app.Finding
	}{
		{"pace then default caps", []string{claudeA + `,"cap":["pace+15"]}`, claudeA + `,"cap":[]}`}, nil},
		{"pace then uncapped", []string{claudeA + `,"cap":["pace+15"]}`, claudeA + `}`}, nil},
		{"default caps at the ceiling then pace", []string{claudeA + `,"cap":[]}`, claudeA + `,"cap":["pace+15"]}`},
			[]app.Finding{never("2", "1")}},
		{"fixed above the ceiling then pace", []string{claudeA + `,"cap":[99,97]}`, claudeA + `,"cap":["pace+50"]}`},
			[]app.Finding{never("2", "1")}},
		{"fixed under the ceiling then pace", []string{claudeA + `,"cap":[90]}`, claudeA + `,"cap":["pace+50"]}`}, nil},
		{"fixed caps both above the ceiling", []string{claudeA + `,"cap":[96]}`, claudeA + `,"cap":[99]}`},
			[]app.Finding{never("2", "1")}},
		{"uncapped then pace", []string{claudeA + `}`, claudeA + `,"cap":["pace+15"]}`}, []app.Finding{never("2", "1")}},
		{"uncapped then uncapped", []string{claudeA + `}`, claudeA + `}`}, []app.Finding{never("2", "1")}},
		{"default caps then uncapped", []string{claudeA + `,"cap":[]}`, claudeA + `}`}, []app.Finding{never("2", "1")}},
		{"capped under the ceiling then uncapped", []string{claudeA + `,"cap":[90]}`, claudeA + `}`}, nil},
		{"uncapped then another account", []string{claudeA + `}`, codexA + `}`}, nil},
		{"another account's uncapped still covers", []string{codexA + `}`, claudeA + `}`}, []app.Finding{never("2", "1")}},
	}
	for _, c := range cases {
		got := onlyNever(runDoctor(t, ceilingConfig(c.choices...)))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// Windows past a cap array take default_cap; under the ceiling, it keeps a
// choice from covering a later uncapped one held only to the ceiling.
func TestNeverPickedMaxUsedDefaultTail(t *testing.T) {
	cfg := strings.Replace(ceilingConfig(claudeA+`,"cap":[96]}`, claudeA+`}`), `"default_cap":95`, `"default_cap":90`, 1)
	if got := onlyNever(runDoctor(t, cfg)); len(got) != 0 {
		t.Errorf("default_cap 90 on the later windows: got %v", got)
	}
	cfg = strings.Replace(cfg, `"default_cap":90`, `"default_cap":97`, 1)
	if got, want := onlyNever(runDoctor(t, cfg)), []app.Finding{never("2", "1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("default_cap 97: got %v, want %v", got, want)
	}
}
