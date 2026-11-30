package core

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/meatlover/modelpick/internal/adapter"
)

// groupPickConfig is the example's accounts plus go-3, with the given profiles.
func groupPickConfig(t *testing.T, profiles string) *Config {
	t.Helper()
	data := `{"version": 1,
  "accounts": {
    "claude-main": {"vendor": "claude", "config_dir": "~/.claude"},
    "go-1": {"vendor": "opencode-go", "key_file": "~/.ssh/opencode-go-api", "key_line": 1},
    "go-2": {"vendor": "opencode-go", "key_file": "~/.ssh/opencode-go-api", "key_line": 2},
    "go-3": {"vendor": "opencode-go", "key_file": "~/.ssh/opencode-go-api", "key_line": 3}
  },
  "schedules": {"deepseek-peak": {"days": ["mon", "tue", "wed", "thu", "fri"], "utc": ["01:00-04:00", "06:00-10:00"]}},
  "profiles": ` + profiles + `}`
	cfg, err := Parse([]byte(data), "group.json", "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// goGroupProfile is profile p: a group of the given go accounts (as in the
// example's tester choices) under algorithm alg, then claude-main uncapped.
func goGroupProfile(alg string, accounts ...string) string {
	members := make([]string, len(accounts))
	for i, a := range accounts {
		members[i] = `{"account": "` + a + `", "model": "opencode-go/deepseek-v4.1", "thinking": null,
			"cap": [95, 95, 98], "skip_during": ["deepseek-peak"]}`
	}
	return `{"p": [
		{"load_balance": "` + alg + `", "choices": [` + strings.Join(members, ",") + `]},
		{"account": "claude-main", "model": "claude-sonnet-5-5", "thinking": "medium"}]}`
}

// goReading is an OpenCode Go reading taken at noon.
func goReading(rolling, monthly float64) *adapter.Reading {
	return reading(noon, win("rolling", 5*hour, rolling), win("weekly", 7*day, 40), win("monthly", 30*day, monthly))
}

// noShuffle keeps the members in file order.
func noShuffle(int, func(i, j int)) {}

// pickedAccount is r's account, or "<none>".
func pickedAccount(r Result) string {
	if r.Account == nil {
		return "<none>"
	}
	return *r.Account
}

func usableGo(accounts ...string) *fakeEnv {
	env := &fakeEnv{usage: map[string]AccountState{}}
	for _, a := range accounts {
		env.usage[a] = AccountState{Reading: goReading(20, 50)}
	}
	return env
}

func TestPickGroupPicksShuffledMember(t *testing.T) {
	cfg := groupPickConfig(t, goGroupProfile("random", "go-1", "go-2", "go-3"))
	cases := []struct {
		name    string
		shuffle func(int, func(i, j int))
		account string
		member  string
	}{
		{"reversed", reverse, "go-3", "1c"},
		{"file order", noShuffle, "go-1", "1a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Pick(cfg, "p", noon, usableGo("go-1", "go-2", "go-3"), tc.shuffle)
			if r.Status != StatusOK || pickedAccount(r) != tc.account {
				t.Fatalf("status %s account %v, want ok %s", r.Status, pickedAccount(r), tc.account)
			}
			want := &LBPick{Algorithm: "random", Choice: 1, Member: tc.member}
			if !reflect.DeepEqual(r.LoadBalance, want) {
				t.Errorf("LoadBalance = %+v, want %+v", r.LoadBalance, want)
			}
			if len(r.Skipped) != 0 {
				t.Errorf("skipped %v, want none: the members not reached were not passed over", r.Skipped)
			}
		})
	}
}

func TestPickGroupFallsThrough(t *testing.T) {
	cfg := groupPickConfig(t, goGroupProfile("random", "go-1", "go-2", "go-3"))
	env := &fakeEnv{
		creds: map[string]adapter.CredStatus{"go-1": {Source: "file: go-1"}},
		usage: map[string]AccountState{
			"go-2": {Reading: goReading(20, 99.5)},
			"go-3": {Reading: goReading(96, 50)},
		},
	}
	r := Pick(cfg, "p", noon, env, reverse)
	if r.Status != StatusOKWithErrors || pickedAccount(r) != "claude-main" {
		t.Fatalf("status %s account %v, want ok_with_errors claude-main", r.Status, pickedAccount(r))
	}
	if r.LoadBalance != nil {
		t.Errorf("LoadBalance = %+v, want nil for a plain choice", r.LoadBalance)
	}
	// The shuffled walk reached go-3 before go-2, but every member's skip is
	// listed in file order, each with its own why, so the output does not
	// depend on the shuffle.
	const m = "opencode-go/deepseek-v4.1"
	want := []Skip{
		{Account: "go-1", Model: m, Why: "credential missing (see errors)"},
		{Account: "go-2", Model: m, Why: "30d window 99.5% >= cap 98"},
		{Account: "go-3", Model: m, Why: "5h window 96% >= cap 95"},
	}
	if !reflect.DeepEqual(r.Skipped, want) {
		t.Errorf("skipped\n%v\nwant\n%v", r.Skipped, want)
	}
	wantErrs := []RunError{{Account: "go-1", Error: "file: go-1: not found"}}
	if !reflect.DeepEqual(r.Errors, wantErrs) {
		t.Errorf("errors %v, want %v", r.Errors, wantErrs)
	}
}

func TestPickGroupLazy(t *testing.T) {
	cfg := groupPickConfig(t, goGroupProfile("random", "go-1", "go-2", "go-3"))
	env := usableGo("go-1", "go-2", "go-3")
	r := Pick(cfg, "p", noon, env, reverse)
	if pickedAccount(r) != "go-3" {
		t.Fatalf("picked %s, want go-3 (first after reversing)", pickedAccount(r))
	}
	if n := env.totalCalls(); n != 1 || env.called["go-3"] != 1 {
		t.Errorf("Usage calls %v, want go-3 once and nothing else", env.called)
	}
}

func TestPickGroupCredentialStatusDeterministic(t *testing.T) {
	cfg := groupPickConfig(t, goGroupProfile("random", "go-1", "go-2", "go-3"))
	picked := map[string]int{}
	for seed := range uint64(20) {
		env := usableGo("go-1", "go-3")
		env.creds = map[string]adapter.CredStatus{"go-2": {Source: "file: go-2"}}
		r := Pick(cfg, "p", noon, env, rand.New(rand.NewPCG(seed, seed)).Shuffle)
		wantErrs := []RunError{{Account: "go-2", Error: "file: go-2: not found"}}
		if r.Status != StatusOKWithErrors || !reflect.DeepEqual(r.Errors, wantErrs) {
			t.Fatalf("seed %d: status %s errors %v, want ok_with_errors %v", seed, r.Status, r.Errors, wantErrs)
		}
		picked[pickedAccount(r)]++
	}
	// Both orders occurred, so the broken member was both before and after
	// the picked one in the shuffle.
	if picked["go-1"] == 0 || picked["go-3"] == 0 {
		t.Errorf("picked %v over 20 seeds, want both go-1 and go-3", picked)
	}
}

func TestPickPlainHasNullLoadBalance(t *testing.T) {
	env := &fakeEnv{usage: map[string]AccountState{"claude-main": {Reading: claudeReading(noon, 40, 50)}}}
	results := map[string]Result{
		"picked": Pick(exampleConfig(t), "coder-difficult", noon, env, nil),
		"failed": Pick(exampleConfig(t), "coder-hard", noon, &fakeEnv{}, nil),
	}
	for name, r := range results {
		if r.LoadBalance != nil {
			t.Errorf("%s: LoadBalance = %+v, want nil", name, r.LoadBalance)
		}
		if !strings.Contains(string(r.JSON()), "\n  \"account_ref\": ") ||
			!strings.Contains(string(r.JSON()), "\n  \"load_balance\": null,\n  \"reason\": ") {
			t.Errorf("%s: JSON lacks \"load_balance\": null after account_ref:\n%s", name, r.JSON())
		}
	}
}

// lastAlgorithm picks the last usable member, ignoring the shuffle, and
// records the accounts of the members it was given.
type lastAlgorithm struct{ given *[]string }

func (a lastAlgorithm) Pick(m Members) (int, bool) {
	*a.given = nil
	for _, c := range m.Choices {
		*a.given = append(*a.given, c.Account)
	}
	for i := len(m.Choices) - 1; i >= 0; i-- {
		if m.Usable(i) {
			return i, true
		}
	}
	return 0, false
}

// TestPickUsesAlgorithmTable shows the table is pick's only source of
// algorithms (spec §10), and that an algorithm is given the members that
// passed the local checks (spec §5). It mutates Algorithms, so no t.Parallel.
func TestPickUsesAlgorithmTable(t *testing.T) {
	var given []string
	Algorithms["test-last"] = lastAlgorithm{&given}
	defer delete(Algorithms, "test-last")
	cfg := groupPickConfig(t, goGroupProfile("test-last", "go-1", "go-2", "go-3"))
	// With the members in file order, random would pick go-1.
	r := Pick(cfg, "p", noon, usableGo("go-1", "go-2", "go-3"), noShuffle)
	if pickedAccount(r) != "go-3" {
		t.Fatalf("picked %s, want go-3 (the fake algorithm's choice)", pickedAccount(r))
	}
	want := &LBPick{Algorithm: "test-last", Choice: 1, Member: "1c"}
	if !reflect.DeepEqual(r.LoadBalance, want) {
		t.Errorf("LoadBalance = %+v, want %+v", r.LoadBalance, want)
	}
	if !reflect.DeepEqual(given, []string{"go-1", "go-2", "go-3"}) {
		t.Errorf("algorithm was given %q, want all three members", given)
	}
	// go-3 has no credential: it fails the local checks, so the algorithm
	// is given go-1 and go-2 only, and its index 1 is member 1b.
	env := usableGo("go-1", "go-2", "go-3")
	env.creds = map[string]adapter.CredStatus{"go-3": {Source: "test: go-3"}}
	r = Pick(cfg, "p", noon, env, noShuffle)
	if !reflect.DeepEqual(given, []string{"go-1", "go-2"}) {
		t.Errorf("algorithm was given %q, want the survivors go-1, go-2", given)
	}
	want = &LBPick{Algorithm: "test-last", Choice: 1, Member: "1b"}
	if pickedAccount(r) != "go-2" || !reflect.DeepEqual(r.LoadBalance, want) {
		t.Errorf("picked %s %+v, want go-2 %+v", pickedAccount(r), r.LoadBalance, want)
	}
}

// TestPickGroupPositionNumber: choice is the group's position, not its flat
// index (2 here, flat index 2 would read 3), and member labels count within
// the group.
func TestPickGroupPositionNumber(t *testing.T) {
	cfg := groupPickConfig(t, `{"p": [
		{"load_balance": "random", "choices": [
			{"account": "go-1", "model": "m", "thinking": null, "cap": [10]},
			{"account": "go-1", "model": "m2", "thinking": null, "cap": [10]}]},
		{"load_balance": "random", "choices": [
			{"account": "go-2", "model": "m", "thinking": null},
			{"account": "go-3", "model": "m", "thinking": null}]}]}`)
	env := &fakeEnv{usage: map[string]AccountState{"go-1": {Reading: goReading(50, 50)}}}
	r := Pick(cfg, "p", noon, env, reverse)
	want := &LBPick{Algorithm: "random", Choice: 2, Member: "2b"}
	if pickedAccount(r) != "go-3" || !reflect.DeepEqual(r.LoadBalance, want) {
		t.Fatalf("account %s LoadBalance %+v, want go-3 %+v", pickedAccount(r), r.LoadBalance, want)
	}
	if len(r.Skipped) != 2 {
		t.Errorf("skipped %v, want both members of the first group", r.Skipped)
	}
}

// leftPerHourProfile is profile p: a most_left_per_hour group of the given
// members, then claude-main uncapped.
func leftPerHourProfile(members ...string) string {
	return `{"p": [
		{"load_balance": "most_left_per_hour", "choices": [` + strings.Join(members, ",") + `]},
		{"account": "claude-main", "model": "claude-sonnet-5-5", "thinking": "medium"}]}`
}

// goMember is a go account's member, capped [95, 95, 95] when capped.
func goMember(account string, capped bool) string {
	cap := ""
	if capped {
		cap = `, "cap": [95, 95, 95]`
	}
	return `{"account": "` + account + `", "model": "opencode-go/deepseek-v4.1", "thinking": null` + cap + `}`
}

// goMonthReading is an OpenCode Go reading at noon whose 5h window is at
// rolling and whose 30d window is at monthly and resets resetsIn after noon.
func goMonthReading(rolling, monthly float64, resetsIn time.Duration) *adapter.Reading {
	return reading(noon, resetIn(5*hour, rolling, 2*hour), resetIn(7*day, 40, 3*day), resetIn(30*day, monthly, resetsIn))
}

// shuffles are the orders a result must not depend on.
func shuffles() map[string]Shuffle {
	return map[string]Shuffle{
		"file order": noShuffle,
		"reversed":   reverse,
		"seed 1":     rand.New(rand.NewPCG(1, 1)).Shuffle,
		"seed 2":     rand.New(rand.NewPCG(2, 7)).Shuffle,
	}
}

// TestPickMostLeftPerHour is the owner's case of 2026-11-29: three keys at 2%,
// 2% and 4% of their 30d windows, resetting in 24, 3 and 18 days. go-2 has
// the most left per hour (98/72 against 98/576 and 96/432), so it is picked
// whatever the shuffle.
func TestPickMostLeftPerHour(t *testing.T) {
	cfg := groupPickConfig(t, leftPerHourProfile(goMember("go-1", true), goMember("go-2", true), goMember("go-3", true)))
	for name, shuffle := range shuffles() {
		t.Run(name, func(t *testing.T) {
			env := &fakeEnv{usage: map[string]AccountState{
				"go-1": {Reading: goMonthReading(20, 2, 24*day)},
				"go-2": {Reading: goMonthReading(20, 2, 3*day)},
				"go-3": {Reading: goMonthReading(20, 4, 18*day)},
			}}
			r := Pick(cfg, "p", noon, env, shuffle)
			want := &LBPick{Algorithm: "most_left_per_hour", Choice: 1, Member: "1b"}
			if r.Status != StatusOK || pickedAccount(r) != "go-2" || !reflect.DeepEqual(r.LoadBalance, want) {
				t.Fatalf("status %s account %s LoadBalance %+v, want ok go-2 %+v", r.Status, pickedAccount(r), r.LoadBalance, want)
			}
			if len(r.Skipped) != 0 {
				t.Errorf("skipped %v, want none", r.Skipped)
			}
			// Every member is ranked, so every account is read, once.
			if want := map[string]int{"go-1": 1, "go-2": 1, "go-3": 1}; !reflect.DeepEqual(env.called, want) {
				t.Errorf("Usage calls %v, want %v", env.called, want)
			}
		})
	}
}

// TestPickMostLeftPerHourCapFirst: a member at its cap is skipped however
// well it scores, and the next best is picked; equal scores go to file order.
func TestPickMostLeftPerHourCapFirst(t *testing.T) {
	cfg := groupPickConfig(t, leftPerHourProfile(goMember("go-1", true), goMember("go-2", true), goMember("go-3", true)))
	env := &fakeEnv{usage: map[string]AccountState{
		"go-1": {Reading: goMonthReading(20, 2, 24*day)},
		"go-2": {Reading: goMonthReading(96, 2, 3*day)},
		"go-3": {Reading: goMonthReading(20, 4, 18*day)},
	}}
	r := Pick(cfg, "p", noon, env, reverse)
	want := &LBPick{Algorithm: "most_left_per_hour", Choice: 1, Member: "1c"}
	if pickedAccount(r) != "go-3" || !reflect.DeepEqual(r.LoadBalance, want) {
		t.Fatalf("account %s LoadBalance %+v, want go-3 %+v", pickedAccount(r), r.LoadBalance, want)
	}
	wantSkip := []Skip{{Account: "go-2", Model: "opencode-go/deepseek-v4.1", Why: "5h window 96% >= cap 95"}}
	if !reflect.DeepEqual(r.Skipped, wantSkip) {
		t.Errorf("skipped %v, want %v", r.Skipped, wantSkip)
	}

	for name, shuffle := range shuffles() {
		same := goMonthReading(20, 10, 5*day)
		env := &fakeEnv{usage: map[string]AccountState{"go-1": {Reading: same}, "go-2": {Reading: same}, "go-3": {Reading: same}}}
		r := Pick(cfg, "p", noon, env, shuffle)
		if r.LoadBalance == nil || r.LoadBalance.Member != "1a" {
			t.Errorf("%s: equal scores picked %+v, want member 1a", name, r.LoadBalance)
		}
	}
}

// TestPickMostLeftPerHourUnreadable: an uncapped member whose usage cannot be
// read has no score, so it ranks after a scored member even when it comes
// first in the file; it is picked only when every scored member is capped
// out. Either way its failure is reported.
func TestPickMostLeftPerHourUnreadable(t *testing.T) {
	cfg := groupPickConfig(t, leftPerHourProfile(goMember("go-1", false), goMember("go-2", true)))
	wantErrs := []RunError{{Account: "go-1", Error: "usage endpoint down"}}
	cases := []struct {
		name, account, member string
		go2                   *adapter.Reading
	}{
		{"scored member wins", "go-2", "1b", goMonthReading(20, 50, 20*day)},
		{"scored member capped out", "go-1", "1a", goMonthReading(96, 50, 20*day)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := &fakeEnv{usage: map[string]AccountState{
				"go-1": {Err: errors.New("usage endpoint down")},
				"go-2": {Reading: c.go2},
			}}
			r := Pick(cfg, "p", noon, env, noShuffle)
			want := &LBPick{Algorithm: "most_left_per_hour", Choice: 1, Member: c.member}
			if r.Status != StatusOKWithErrors || pickedAccount(r) != c.account || !reflect.DeepEqual(r.LoadBalance, want) {
				t.Fatalf("status %s account %s LoadBalance %+v, want ok_with_errors %s %+v",
					r.Status, pickedAccount(r), r.LoadBalance, c.account, want)
			}
			if !reflect.DeepEqual(r.Errors, wantErrs) {
				t.Errorf("errors %v, want %v", r.Errors, wantErrs)
			}
			if want := map[string]int{"go-1": 1, "go-2": 1}; !reflect.DeepEqual(env.called, want) {
				t.Errorf("Usage calls %v, want %v", env.called, want)
			}
		})
	}
}

// TestPickMostLeftPerHourFallsThrough: with every member capped out the walk
// goes on to the next position, and the skips are in file order.
func TestPickMostLeftPerHourFallsThrough(t *testing.T) {
	cfg := groupPickConfig(t, leftPerHourProfile(goMember("go-1", true), goMember("go-2", true), goMember("go-3", true)))
	env := &fakeEnv{usage: map[string]AccountState{
		"go-1": {Reading: goMonthReading(96, 2, 24*day)},
		"go-2": {Reading: goMonthReading(20, 97, 3*day)},
		"go-3": {Reading: goMonthReading(99, 4, 18*day)},
	}}
	r := Pick(cfg, "p", noon, env, reverse)
	if r.Status != StatusOK || pickedAccount(r) != "claude-main" || r.LoadBalance != nil {
		t.Fatalf("status %s account %s LoadBalance %+v, want ok claude-main nil", r.Status, pickedAccount(r), r.LoadBalance)
	}
	const m = "opencode-go/deepseek-v4.1"
	want := []Skip{
		{Account: "go-1", Model: m, Why: "5h window 96% >= cap 95"},
		{Account: "go-2", Model: m, Why: "30d window 97% >= cap 95"},
		{Account: "go-3", Model: m, Why: "5h window 99% >= cap 95"},
	}
	if !reflect.DeepEqual(r.Skipped, want) {
		t.Errorf("skipped\n%v\nwant\n%v", r.Skipped, want)
	}
}
