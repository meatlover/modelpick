package app

import (
	"fmt"
	"sort"

	"github.com/meatlover/modelpick/internal/core"
)

// scheduleFindings warns about each schedule that matches no minute.
func scheduleFindings(cfg *core.Config, add func(sev, subject, msg string)) {
	for name, s := range cfg.Schedules {
		if s.Week() == (core.Week{}) {
			add(sevWarning, "schedule "+name, "empty")
		}
	}
}

// profileLabels names each flat choice of a profile by its position ("1",
// "2a", "2b", …): the form doctor subjects use.
func profileLabels(choices []core.Choice) []string {
	groups, _ := core.ChoiceGroups(choices)
	return core.Labels(groups)
}

// profilePositions folds a profile's choices into positions.
func profilePositions(choices []core.Choice) []core.Position {
	return core.Positions(core.ChoiceGroups(choices))
}

// neverFindings warns about each position that an earlier position always
// beats (spec §8.4, load balancing §7): the later one never gets picked. A
// plain choice is covered by an earlier position when the members of that
// position that outrank it can run at every minute it can; a group is covered
// when every member is. The warning names the lowest covering position (for a
// group, the highest of its members' lowest ones), once. Members of one group
// never warn against each other; identicalMemberFindings covers duplicates.
func neverFindings(cfg *core.Config, profile string, add func(sev, subject, msg string)) {
	choices := cfg.Profiles[profile]
	runs := make([]core.Week, len(choices))
	for i, c := range choices {
		runs[i] = runTime(cfg, c)
	}
	positions := profilePositions(choices)
	for q := 1; q < len(positions); q++ {
		by := -1
		for i := positions[q].Start; i < positions[q].End; i++ {
			p := coveringPosition(cfg, choices, runs, positions[:q], i)
			if p < 0 {
				by = -1
				break
			}
			by = max(by, p)
		}
		if by >= 0 {
			add(sevWarning, fmt.Sprintf("profile %s, choice %d", profile, q+1),
				fmt.Sprintf("never picked, choice %d always wins first", by+1))
		}
	}
}

// coveringPosition is the lowest of the earlier positions that has at least
// one member outranking choice i and whose outranking members together run at
// every minute choice i can, or -1. A position with no outranking member
// covers nothing, even a choice that never runs.
func coveringPosition(cfg *core.Config, choices []core.Choice, runs []core.Week, earlier []core.Position, i int) int {
	for p, pos := range earlier {
		var covered core.Week
		outranked := false
		for j := pos.Start; j < pos.End; j++ {
			if outranks(cfg, choices[j], choices[i]) {
				covered, outranked = union(covered, runs[j]), true
			}
		}
		if outranked && subset(runs[i], covered) {
			return p
		}
	}
	return -1
}

// identicalMemberFindings warns about a group member with the same account,
// model and thinking as an earlier member of its group, which is likely a
// slip: under random it doubles that model's chance; under
// most_left_per_hour the two score the same and ties go to file order, so
// the later one is picked only when the earlier is skipped.
func identicalMemberFindings(profile string, choices []core.Choice, add func(sev, subject, msg string)) {
	labels := profileLabels(choices)
	for _, pos := range profilePositions(choices) {
		if pos.LoadBalance == "" {
			continue
		}
		for k := pos.Start + 1; k < pos.End; k++ {
			for j := pos.Start; j < k; j++ {
				if sameModelChoice(choices[j], choices[k]) {
					msg := fmt.Sprintf("same as choice %s; doubles its chance in the load balancing group", labels[j])
					if pos.LoadBalance == "most_left_per_hour" {
						msg = fmt.Sprintf("same as choice %s; picked only when %s is skipped", labels[j], labels[j])
					}
					add(sevWarning, fmt.Sprintf("profile %s, choice %s", profile, labels[k]), msg)
					break
				}
			}
		}
	}
}

func sameModelChoice(a, b core.Choice) bool {
	if a.Account != b.Account || a.Model != b.Model || (a.Thinking == nil) != (b.Thinking == nil) {
		return false
	}
	return a.Thinking == nil || *a.Thinking == *b.Thinking
}

// runTime is the minutes of the UTC week a choice may run: every minute but
// its skip_during union, or its allow_during union.
func runTime(cfg *core.Config, c core.Choice) core.Week {
	var w core.Week
	if len(c.AllowDuring) > 0 {
		for _, name := range c.AllowDuring {
			w = union(w, cfg.Schedules[name].Week())
		}
		return w
	}
	var skipped core.Week
	for _, name := range c.SkipDuring {
		skipped = union(skipped, cfg.Schedules[name].Week())
	}
	for d := range w {
		for m := range w[d] {
			w[d][m] = !skipped[d][m]
		}
	}
	return w
}

func union(a, b core.Week) core.Week {
	for d := range a {
		for m := range a[d] {
			a[d][m] = a[d][m] || b[d][m]
		}
	}
	return a
}

// subset reports whether every minute of a is in b.
func subset(a, b core.Week) bool {
	for d := range a {
		for m := range a[d] {
			if a[d][m] && !b[d][m] {
				return false
			}
		}
	}
	return true
}

// outranks reports whether j passes its caps whenever i does: j is uncapped
// and its account has no ceiling (max_used), or both are the same account
// and model with j's limit at least i's at every position. With a ceiling an
// uncapped choice is held to it at every position, and a fixed limit of j at
// or above the ceiling is at least anything i has there, pace included (i is
// held to the ceiling too); any other fixed/pace mix is not compared.
func outranks(cfg *core.Config, j, i core.Choice) bool {
	ceiling, hasCeiling := cfg.MaxUsed[j.Account]
	if !j.Capped && !hasCeiling {
		return true
	}
	if j.Account != i.Account || j.Model != i.Model || (!i.Capped && !hasCeiling) {
		return false
	}
	// One position past the longer array: the default_cap every later
	// window, and every window of unknown length, takes.
	n := max(len(j.Cap), len(i.Cap)) + 1
	for p := 0; p < n; p++ {
		a, jLimited := limitAt(cfg, j, p)
		b, iLimited := limitAt(cfg, i, p)
		if !jLimited || !iLimited {
			// The guards above leave both limited; were they reordered, no
			// limit still beats any limit and loses to none.
			return !jLimited
		}
		atCeiling := hasCeiling && a.Kind == core.CapFixed && a.N >= ceiling
		if !atCeiling && (a.Kind != b.Kind || a.N < b.N) {
			return false
		}
	}
	return true
}

// limitAt is what position p of c is held to: its cap element ("default"
// and absent positions read as the default cap), or, for an uncapped choice
// of an account with a ceiling, the ceiling. limited is false for an
// uncapped choice of an account without one: it has no limit at all.
// Lowering a fixed element to the ceiling would change no comparison in
// outranks, so it is not done.
func limitAt(cfg *core.Config, c core.Choice, p int) (e core.CapElem, limited bool) {
	if !c.Capped {
		ceiling, ok := cfg.MaxUsed[c.Account]
		return core.CapElem{Kind: core.CapFixed, N: ceiling}, ok
	}
	return capAt(c.Cap, p, cfg.Settings.DefaultCap), true
}

// capAt is position p of a cap array with "default" and absent positions
// read as the default cap.
func capAt(caps []core.CapElem, p int, defaultCap float64) core.CapElem {
	if p >= len(caps) || caps[p].Kind == core.CapDefault {
		return core.CapElem{Kind: core.CapFixed, N: defaultCap}
	}
	return caps[p]
}

func sortedProfiles(cfg *core.Config) []string {
	out := make([]string, 0, len(cfg.Profiles))
	for n := range cfg.Profiles {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
