package fonts

import (
	"bytes"
	"testing"
	"unicode/utf16"
)

// The name table of a font has the full name of the face in UTF-16. The
// test looks for it without a font parser, which would be a new
// dependency of every module that requires this one.
func TestSemiBoldIsTheSemiboldFaceOfNotoSans(t *testing.T) {
	var name []byte
	for _, unit := range utf16.Encode([]rune("Noto Sans SemiBold")) {
		name = append(name, byte(unit>>8), byte(unit))
	}

	if !bytes.HasPrefix(SemiBold, []byte{0, 1, 0, 0}) {
		t.Errorf("the file starts with %x, want the header of a TrueType font", SemiBold[:min(4, len(SemiBold))])
	}
	if !bytes.Contains(SemiBold, name) {
		t.Error("the file does not have the name Noto Sans SemiBold")
	}
}
