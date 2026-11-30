package app

import (
	"testing"

	"github.com/meatlover/modelpick/internal/core"
)

// limitAt says when a choice has no limit at all (uncapped, on an account
// without max_used) instead of reading that as a fixed cap of 0.
func TestLimitAt(t *testing.T) {
	cfg := &core.Config{
		Settings: core.Settings{DefaultCap: 90},
		MaxUsed:  map[string]float64{"ceiled": 95},
	}
	pace := core.CapElem{Kind: core.CapPace, N: 10}
	cases := []struct {
		name        string
		c           core.Choice
		want        core.CapElem
		wantLimited bool
	}{
		{"uncapped, no ceiling", core.Choice{Account: "free"}, core.CapElem{}, false},
		{"uncapped, ceiling", core.Choice{Account: "ceiled"}, core.CapElem{Kind: core.CapFixed, N: 95}, true},
		{"empty cap", core.Choice{Account: "free", Capped: true}, core.CapElem{Kind: core.CapFixed, N: 90}, true},
		{"pace", core.Choice{Account: "free", Capped: true, Cap: []core.CapElem{pace}}, pace, true},
	}
	for _, c := range cases {
		got, limited := limitAt(cfg, c.c, 0)
		if limited != c.wantLimited || (limited && got != c.want) {
			t.Errorf("%s: limitAt = %+v, %v; want %+v, %v", c.name, got, limited, c.want, c.wantLimited)
		}
	}
}
