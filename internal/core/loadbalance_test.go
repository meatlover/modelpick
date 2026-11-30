package core

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meatlover/modelpick/internal/adapter"
)

func TestLabels(t *testing.T) {
	got := Labels([]int{0, 1, 1, 0, 2, 2})
	if want := []string{"1", "2a", "2b", "3", "4a", "4b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Labels = %q, want %q", got, want)
	}
	// Adjacent groups are separate positions; letters run past z.
	groups := []int{1, 1, 2}
	for len(groups) < 30 {
		groups = append(groups, 3)
	}
	got = Labels(groups)
	if len(got) != 30 {
		t.Fatalf("Labels returned %d labels for 30 choices", len(got))
	}
	if got[1] != "1b" || got[2] != "2a" || got[28] != "3z" || got[29] != "3aa" {
		t.Errorf("Labels = %q", got)
	}
}

func TestPositions(t *testing.T) {
	got := Positions([]int{0, 1, 1, 2, 2, 2, 0}, []string{"", "random", "random", "x", "x", "x", ""})
	want := []Position{{0, 1, ""}, {1, 3, "random"}, {3, 6, "x"}, {6, 7, ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Positions = %+v, want %+v", got, want)
	}
}

// reverse is a fixed shuffle: it reverses the order.
func reverse(n int, swap func(i, j int)) {
	for i := 0; i < n/2; i++ {
		swap(i, n-1-i)
	}
}

func TestRandomAlgorithm(t *testing.T) {
	alg := Algorithms["random"]
	var asked []int
	usable := func(ok ...int) func(int) bool {
		asked = nil
		return func(i int) bool {
			asked = append(asked, i)
			for _, o := range ok {
				if o == i {
					return true
				}
			}
			return false
		}
	}
	// Shuffled order is 3 2 1 0: 3 is unusable, 2 is the first usable.
	i, ok := alg.Pick(Members{Choices: make([]Choice, 4), Usable: usable(0, 2), Shuffle: reverse})
	if !ok || i != 2 {
		t.Errorf("Pick = %d, %v; want 2, true", i, ok)
	}
	if !reflect.DeepEqual(asked, []int{3, 2}) {
		t.Errorf("usable asked %v, want [3 2] (lazy, in shuffled order)", asked)
	}
	if i, ok := alg.Pick(Members{Choices: make([]Choice, 3), Usable: usable(), Shuffle: reverse}); ok || i != 0 {
		t.Errorf("none usable: Pick = %d, %v; want 0, false", i, ok)
	}
	if !reflect.DeepEqual(asked, []int{2, 1, 0}) {
		t.Errorf("none usable: asked %v, want all three", asked)
	}
}

type firstAlgorithm struct{}

func (firstAlgorithm) Pick(m Members) (int, bool) {
	for i := range m.Choices {
		if m.Usable(i) {
			return i, true
		}
	}
	return 0, false
}

func TestAlgorithmsTableIsTheOnlyList(t *testing.T) {
	src := groupConfig(`"load_balance":"test-only"`)
	if _, err := Parse([]byte(src), "c.json", "/h"); err == nil || !strings.Contains(err.Error(), "test-only") {
		t.Fatalf("before registering: err = %v, want unknown algorithm", err)
	}
	Algorithms["test-only"] = firstAlgorithm{}
	defer delete(Algorithms, "test-only")
	cfg, err := Parse([]byte(src), "c.json", "/h")
	if err != nil {
		t.Fatalf("a registered algorithm was refused: %v", err)
	}
	if lb := cfg.Profiles["tester"][0].LoadBalance; lb != "test-only" {
		t.Errorf("LoadBalance = %q", lb)
	}
	if names := AlgorithmNames(); !reflect.DeepEqual(names, []string{"most_left_per_hour", "random", "test-only"}) {
		t.Errorf("AlgorithmNames = %q", names)
	}
}

// resetIn is a window of the given length and used share that resets d after
// noon.
func resetIn(length time.Duration, used float64, d time.Duration) adapter.Window {
	return adapter.Window{Length: length, UsedPct: used, ResetsAt: noon.Add(d)}
}

func TestLeftPerHour(t *testing.T) {
	noReset := resetIn(30*day, 2, 0)
	noReset.ResetsAt = time.Time{}
	unknown := adapter.Window{Label: "credits", UsedPct: 10, ResetsAt: noon.Add(hour)}
	cases := []struct {
		name  string
		ws    []adapter.Window
		score float64
		ok    bool
	}{
		// The 5h window has more left per hour (90/1); the 30d one is used.
		{"longest window", []adapter.Window{resetIn(5*hour, 10, hour), resetIn(30*day, 2, 72*hour)}, 98.0 / 72, true},
		{"longest window listed first", []adapter.Window{resetIn(30*day, 2, 72*hour), resetIn(5*hour, 10, hour)}, 98.0 / 72, true},
		{"equal lengths: the first", []adapter.Window{resetIn(7*day, 50, 10*hour), resetIn(7*day, 0, hour)}, 50.0 / 10, true},
		{"unknown length is never the longest", []adapter.Window{unknown, resetIn(5*hour, 40, 2*hour)}, 60.0 / 2, true},
		{"reset 10s away: one minute floor", []adapter.Window{resetIn(30*day, 40, 10*time.Second)}, 60.0 * 60, true},
		{"reset passed: one minute floor", []adapter.Window{resetIn(30*day, 40, -hour)}, 60.0 * 60, true},
		{"longest window has no reset time", []adapter.Window{resetIn(5*hour, 10, hour), noReset}, 0, false},
		{"no windows", nil, 0, false},
		{"only unknown lengths", []adapter.Window{unknown}, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			score, ok := LeftPerHour(c.ws, noon)
			if ok != c.ok || math.Abs(score-c.score) > 1e-9 || math.IsInf(score, 0) || math.IsNaN(score) {
				t.Errorf("LeftPerHour = %v, %v; want %v, %v", score, ok, c.score, c.ok)
			}
		})
	}
}

// TestMostLeftPerHourAlgorithm: the top score among usable members wins, ties
// go to file order, members without a score come after every scored one, and
// every member is asked about usable before any is ranked.
func TestMostLeftPerHourAlgorithm(t *testing.T) {
	alg := Algorithms["most_left_per_hour"]
	month := func(used float64, d time.Duration) []adapter.Window {
		return []adapter.Window{resetIn(30*day, used, d)}
	}
	cases := []struct {
		name    string
		windows [][]adapter.Window // nil: usage unknown
		usable  []bool
		want    int
		ok      bool
	}{
		{"top score", [][]adapter.Window{month(2, 24*day), month(2, 3*day), month(4, 18*day)}, []bool{true, true, true}, 1, true},
		{"unusable top score is passed over", [][]adapter.Window{month(2, 24*day), month(2, 3*day), month(4, 18*day)}, []bool{true, false, true}, 2, true},
		{"tie: file order", [][]adapter.Window{month(50, 2*day), month(0, 4*day), month(50, 2*day)}, []bool{true, true, true}, 0, true},
		{"scored before unscored", [][]adapter.Window{nil, {{Label: "x", UsedPct: 1}}, month(99, 30*day)}, []bool{true, true, true}, 2, true},
		{"no score: file order", [][]adapter.Window{month(1, day), nil, {}}, []bool{false, true, true}, 1, true},
		{"none usable", [][]adapter.Window{month(1, day), month(1, day)}, []bool{false, false}, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var asked []string
			m := Members{
				Choices: make([]Choice, len(c.windows)),
				Now:     noon,
				Usable: func(i int) bool {
					asked = append(asked, "usable")
					return c.usable[i]
				},
				Windows: func(i int) []adapter.Window {
					asked = append(asked, "windows")
					return c.windows[i]
				},
				Shuffle: reverse,
			}
			i, ok := alg.Pick(m)
			if i != c.want || ok != c.ok {
				t.Errorf("Pick = %d, %v; want %d, %v", i, ok, c.want, c.ok)
			}
			n := len(c.windows)
			if len(asked) < n || !reflect.DeepEqual(asked[:n], slices.Repeat([]string{"usable"}, n)) || slices.Contains(asked[n:], "usable") {
				t.Errorf("asked %q, want usable for every member before any windows", asked)
			}
		})
	}
}
