package chordear

// These come from how songs are made, not from counting songs. A chord is written as its
// distance from the root of the major key, and a minor chord has 12 more. A song in a minor key
// has the chords of its relative major, so vi is its home.

const (
	unusual = 0.004 // A chord that isn't in the list below.
	anyWay  = 0.02  // The share of changes that keep to no rule.
)

// usual is how often each chord comes in a key: I, V, IV and vi most, then ii and iii, then what
// songs borrow, such as bVII in rock and II, III, and VI on the way to V, vi, and ii.
var usual = func() (all [chords]float64) {
	for i := range all {
		all[i] = unusual
	}
	for _, each := range []struct {
		chord int
		often float64
	}{
		{0, 0.24}, {7, 0.18}, {5, 0.17}, {12 + 9, 0.13}, {12 + 2, 0.07}, {12 + 4, 0.05},
		{10, 0.03}, {2, 0.025}, {4, 0.02}, {9, 0.02}, {3, 0.012}, {8, 0.012}, {12 + 5, 0.012},
		{12 + 7, 0.01}, {12, 0.01},
	} {
		all[each.chord] = each.often
	}
	var sum float64
	for _, often := range all {
		sum += often
	}
	for i := range all {
		all[i] /= sum
	}
	return all
}()

// follows is what comes after a chord when it changes: the usual ones, and more often those to
// which it leads.
var follows = func() (all [chords][chords]float64) {
	for from := range all {
		all[from] = usual
	}
	for _, each := range []struct {
		from, to int
		more     float64
	}{
		{7, 0, 2}, {5, 0, 1.5}, {5, 7, 1.5}, {0, 5, 1.5}, {0, 7, 1.3}, // I, IV, and V
		{12 + 2, 7, 3}, {12 + 9, 5, 2}, {12 + 4, 12 + 9, 1.5}, {12 + 4, 5, 1.5}, // the minor ones
		{4, 12 + 9, 4}, {2, 7, 3}, {9, 12 + 2, 3}, // dominants of other chords
		{10, 5, 2.5}, {8, 10, 4}, {3, 5, 2}, {12 + 5, 0, 2}, // borrowed ones
	} {
		all[each.from][each.to] *= each.more
	}
	for from := range all {
		all[from][from] = 0
		var sum float64
		for _, often := range all[from] {
			sum += often
		}
		for to := range all[from] {
			all[from][to] = all[from][to]/sum*(1-anyWay) + anyWay/chords
		}
		all[from][from] = 0
	}
	return all
}()
