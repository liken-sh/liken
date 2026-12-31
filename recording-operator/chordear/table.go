package chordear

//go:generate go test -run TestLearnTheTable -learn -timeout 30m

// learned says how much each note speaks for a chord, for a major one and for a minor one: 12
// notes from the root up, the same 12 in the bass, and last what a chord has before any sound.
// TestLearnTheTable makes it from music that a program made up.
var learned = table{
	{
		3.89, -1.13, -0.59, -2.08, 3.32, -1.40, -0.53, 2.46, -1.06, -1.37, -0.63, -0.89,
		3.44, -0.19, -0.69, -1.24, 0.66, -0.30, -0.50, 1.56, -1.23, -0.99, 0.07, -0.58,
		0.08,
	},
	{
		3.91, -1.16, -0.40, 3.49, -2.07, -1.79, -0.51, 2.51, -1.62, -1.29, 0.13, -1.21,
		3.62, -0.41, -0.68, 0.64, -1.49, -0.24, -0.48, 1.77, -0.86, -1.49, -0.12, -0.27,
		-0.08,
	},
}
