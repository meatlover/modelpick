package core

import (
	"math"
	"strconv"
	"time"

	"github.com/meatlover/modelpick/internal/adapter"
)

// Members is what an Algorithm is given about a group's members still in play
// (those that passed the checks that read no usage); i in Usable and Windows,
// and in Pick's result, indexes Choices.
type Members struct {
	Choices []Choice
	Now     time.Time
	// Usable applies the cap steps to one member and records its skip. It is
	// lazy and may read usage, so an algorithm asks only as far as it must.
	Usable func(i int) bool
	// Windows is the member's windows after ApplyResets and OrderWindows for
	// its model, or nil when its usage is unknown. It reads usage (once per
	// account in a pick).
	Windows func(i int) []adapter.Window
	Shuffle Shuffle
}

// Algorithm chooses one member of a load balancing group. Pick returns the
// index of the chosen member, or false when no member is usable.
type Algorithm interface {
	Pick(m Members) (int, bool)
}

// Algorithms is the one list of load balancing algorithms: validation, pick
// and the ui all read it. A new algorithm is a new entry here.
var Algorithms = map[string]Algorithm{
	"random":             randomAlgorithm{},
	"most_left_per_hour": mostLeftPerHour{},
}

// AlgorithmNames returns the names in Algorithms, sorted.
func AlgorithmNames() []string { return sortedKeys(Algorithms) }

// randomAlgorithm tries the members in shuffled order and picks the first
// usable one.
type randomAlgorithm struct{}

func (randomAlgorithm) Pick(m Members) (int, bool) {
	order := make([]int, len(m.Choices))
	for i := range order {
		order[i] = i
	}
	m.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	for _, i := range order {
		if m.Usable(i) {
			return i, true
		}
	}
	return 0, false
}

// mostLeftPerHour picks the usable member with the top LeftPerHour score, so
// the quota that lapses soonest is spent first (most_left_per_hour spec). It
// asks Usable about every member before ranking, so caps and max_used skip a
// member however well it scores, and it reads every usable member's usage.
// Ties go to file order; members without a score rank after every scored
// one, in file order. It ignores the shuffle.
type mostLeftPerHour struct{}

func (mostLeftPerHour) Pick(m Members) (int, bool) {
	var usable []int
	for i := range m.Choices {
		if m.Usable(i) {
			usable = append(usable, i)
		}
	}
	if len(usable) == 0 {
		return 0, false
	}
	best, bestScore := usable[0], math.Inf(-1)
	for _, i := range usable {
		if score, ok := LeftPerHour(m.Windows(i), m.Now); ok && score > bestScore {
			best, bestScore = i, score
		}
	}
	return best, true
}

// LeftPerHour scores ordered windows (most_left_per_hour spec): the share
// left on the longest window, (100 − used%), over the hours until it resets,
// floored at one minute so a reset seconds away (or just passed) stays
// finite. The longest window is the one of greatest Length; on a tie, the
// first. It returns false when there is no score: no window of known length,
// or a longest window without a reset time.
func LeftPerHour(ws []adapter.Window, now time.Time) (float64, bool) {
	longest := -1
	for i, w := range ws {
		if w.Length > 0 && (longest < 0 || w.Length > ws[longest].Length) {
			longest = i
		}
	}
	if longest < 0 || ws[longest].ResetsAt.IsZero() {
		return 0, false
	}
	hours := max(ws[longest].ResetsAt.Sub(now).Hours(), 1.0/60)
	return (100 - ws[longest].UsedPct) / hours, true
}

// Position is one place in a profile's order: a plain choice (End = Start+1,
// LoadBalance "") or a group, whose members are the flat choices Start..End-1.
type Position struct {
	Start, End  int
	LoadBalance string
}

// Positions folds a profile's flat choices into positions. groups and lbs
// hold each choice's Group and LoadBalance; a run of equal non-zero group
// ids is one group.
func Positions(groups []int, lbs []string) []Position {
	var out []Position
	for start := 0; start < len(groups); {
		pos := Position{Start: start, End: start + 1}
		if groups[start] != 0 {
			for pos.End < len(groups) && groups[pos.End] == groups[start] {
				pos.End++
			}
			pos.LoadBalance = lbs[start]
		}
		out = append(out, pos)
		start = pos.End
	}
	return out
}

// ChoiceGroups returns each choice's Group and LoadBalance, the input of
// Positions and Labels.
func ChoiceGroups(cs []Choice) ([]int, []string) {
	groups, lbs := make([]int, len(cs)), make([]string, len(cs))
	for i, c := range cs {
		groups[i], lbs[i] = c.Group, c.LoadBalance
	}
	return groups, lbs
}

// DocGroups is ChoiceGroups for the file's choices.
func DocGroups(cs []DocChoice) ([]int, []string) {
	groups, lbs := make([]int, len(cs)), make([]string, len(cs))
	for i, c := range cs {
		groups[i], lbs[i] = c.Group, c.LoadBalance
	}
	return groups, lbs
}

// Labels names each flat choice by its position: "1" for a plain choice,
// "2a", "2b", … for the members of a group at position 2.
func Labels(groups []int) []string {
	out := make([]string, len(groups))
	for n, pos := range Positions(groups, make([]string, len(groups))) {
		num := strconv.Itoa(n + 1)
		if groups[pos.Start] == 0 {
			out[pos.Start] = num
			continue
		}
		for i := pos.Start; i < pos.End; i++ {
			out[i] = num + letters(i-pos.Start)
		}
	}
	return out
}

// letters is a, b, …, z, aa, ab, … for 0, 1, ….
func letters(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('a'+(i-1)%26)) + s
	}
	return s
}
