package app_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/meatlover/modelpick/internal/app"
)

// choice.add next to a trailing uncapped choice of an account with
// max_used. Such a choice is held to the ceiling, so it covers every later
// choice of its own account and model (any cap is at most the ceiling
// there) but nothing else. The new choice (claude-main's first model,
// claude-opus-5-5, cap []) goes before it only when it would be covered,
// else last; either way the new choice is reachable, and the applied file
// is run through doctor to show it.
func TestChoiceAddNextToUncappedUnderCeiling(t *testing.T) {
	const sonnet = `{"account":"claude-main","model":"claude-sonnet-5","thinking":null`
	cases := []struct {
		name       string
		defaultCap string
		trailing   string
		wantAt     int           // the new choice's index
		wantNever  []app.Finding // doctor's never-picked findings after
	}{
		// Another model: the ceiling choice does not cover the new one, so it
		// is not a position that always wins and the new choice goes last.
		{"another model goes last", "95", sonnet + `}`, 1, nil},
		// Same model, default_cap under the ceiling: after the uncapped choice
		// the new one would be covered, before it both stay reachable.
		{"same model goes before", "90", claudeA + `}`, 0, nil},
		// The review's case: same model, default_cap 95 = max_used 95. The two
		// are the same rule, so one is never picked wherever the new one goes;
		// before keeps the new one reachable and doctor names the old one.
		{"same model at the ceiling", "95", claudeA + `}`, 0, []app.Finding{never("2", "1")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := strings.Replace(ceilingConfig(c.trailing), `"default_cap":95`, `"default_cap":`+c.defaultCap, 1)
			d := mustDoc(t, cfg)
			if err := app.ApplyOp(d, "choice.add", json.RawMessage(`{"profile":"p"}`), testOpEnv()); err != nil {
				t.Fatal(err)
			}
			cs := d.Profiles["p"]
			if len(cs) != 2 {
				t.Fatalf("profile p has %d choices, want 2", len(cs))
			}
			if got := cs[c.wantAt]; !got.Capped || got.Model != "claude-opus-5-5" || len(got.Cap) != 0 {
				t.Errorf("choice %d is %+v, want the new claude-opus-5-5 choice with cap []", c.wantAt+1, got)
			}
			if got := onlyNever(runDoctor(t, string(d.Encode()))); !reflect.DeepEqual(got, c.wantNever) {
				t.Errorf("doctor after choice.add: got %v, want %v\n%s", got, c.wantNever, d.Encode())
			}
		})
	}
}

// A trailing uncapped choice of an account without a ceiling still always
// wins: the new choice goes before it, as before max_used existed.
func TestChoiceAddBeforeUncappedWithoutCeiling(t *testing.T) {
	d := mustDoc(t, docConfig("", claudeA+`}`))
	if err := app.ApplyOp(d, "choice.add", json.RawMessage(`{"profile":"p"}`), testOpEnv()); err != nil {
		t.Fatal(err)
	}
	if cs := d.Profiles["p"]; len(cs) != 2 || !cs[0].Capped || cs[1].Capped {
		t.Fatalf("got %+v, want the new capped choice first", cs)
	}
}
