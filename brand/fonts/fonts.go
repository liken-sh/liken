// Package fonts embeds the brand's font for Go programs that draw text.
//
// A program can embed only files of its own module, so a program of another
// module imports this package. It has only the face that a Go
// program draws with, because each embedded file makes the binary larger.
package fonts

import _ "embed"

// SemiBold is the font file of the semibold upright face of Noto Sans. It
// has the Latin, Greek, and Cyrillic scripts. The image of the fonts
// component has a font for every other script.
//
//go:embed NotoSans-SemiBold.ttf
var SemiBold []byte
