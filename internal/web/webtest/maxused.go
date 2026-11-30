package webtest

import (
	"testing"

	"github.com/meatlover/modelpick/internal/web"
)

// accountMaxUsed is the named account's max_used as State lists it.
func accountMaxUsed(t *testing.T, b web.Backend, name string) *float64 {
	t.Helper()
	for _, a := range b.State().Accounts {
		if a.Name == name {
			return a.MaxUsed
		}
	}
	t.Fatalf("%s not listed", name)
	return nil
}

// maxUsedRoundTrip sets an account's max_used through account.set, reads
// it back from State, clears it with null, and checks the refusals, word
// for word so the back ends cannot drift apart: out of 0–100, not a number,
// an unknown account or field. A refusal keeps the sha.
func maxUsedRoundTrip(t *testing.T, h Harness) {
	b := h.New(t)
	name := b.State().Accounts[0].Name
	if m := accountMaxUsed(t, b, name); m != nil {
		t.Fatalf("%s: max_used %v in the fixture, want null", name, *m)
	}
	mustApply(t, b, "account.set", map[string]any{"name": name, "field": "max_used", "value": 92.5})
	if m := accountMaxUsed(t, b, name); m == nil || *m != 92.5 {
		t.Fatalf("%s: max_used %v after setting 92.5", name, m)
	}
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"name": name, "field": "max_used", "value": 101},
			"Account " + name + " max used: 101 is outside 0–100%"},
		{map[string]any{"name": name, "field": "max_used", "value": -1},
			"Account " + name + " max used: -1 is outside 0–100%"},
		{map[string]any{"name": name, "field": "max_used", "value": "95"},
			"Account " + name + ` max used: "95" is not a number`},
		{map[string]any{"name": name, "field": "max_used"},
			"Account " + name + " max used: nothing is not a number"},
		{map[string]any{"name": "wt-no-such-account", "field": "max_used", "value": 95},
			"Unknown account wt-no-such-account"},
		{map[string]any{"name": name, "field": "wt-no-such-field", "value": 95},
			"Account " + name + ": unknown field wt-no-such-field"},
	} {
		before := b.State().SHA256
		_, err := apply(t, b, before, "account.set", c.args)
		if r := mustRefuse(t, err, "account.set"); r.Reason != c.want {
			t.Errorf("account.set %v: reason %q, want %q", c.args, r.Reason, c.want)
		}
		if after := b.State().SHA256; after != before {
			t.Errorf("account.set %v: refused, but the sha moved", c.args)
		}
	}
	if m := accountMaxUsed(t, b, name); m == nil || *m != 92.5 {
		t.Fatalf("%s: max_used %v after refusals, want 92.5", name, m)
	}
	mustApply(t, b, "account.set", map[string]any{"name": name, "field": "max_used", "value": nil})
	if m := accountMaxUsed(t, b, name); m != nil {
		t.Fatalf("%s: max_used %v after clearing, want null", name, *m)
	}
}

// ceiling sets max_used on the account of the choice tagged tg.
func ceiling(tg string, n float64) step {
	return func(t *testing.T, s web.State) opCall {
		_, c := find(t, s, tg)
		return opCall{"account.set", map[string]any{"name": c.Account, "field": "max_used", "value": n}}
	}
}

// otherModel moves tg to its account's second model, so that a new choice
// (the account's first model) is not of its model.
func otherModel(tg string) step {
	return func(t *testing.T, s web.State) opCall {
		i, c := find(t, s, tg)
		ms := s.Models[c.Account]
		if len(ms) < 2 {
			t.Fatalf("%s lists %d models, the scenario needs 2", c.Account, len(ms))
		}
		args := map[string]any{"profile": gp, "index": i, "expect": c, "field": "model", "value": ms[1].ID}
		return opCall{"choice.set", withMemberOf(t, s, tg, args)}
	}
}
