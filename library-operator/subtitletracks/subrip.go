package subtitletracks

import (
	"bytes"
	"fmt"
)

// SubRip is the cues as a SubRip file, the plain form that every player and
// every reader of this catalog takes.
func SubRip(cues []Cue) []byte {
	var file bytes.Buffer
	for i, cue := range cues {
		fmt.Fprintf(&file, "%d\n%s --> %s\n%s\n\n", i+1, subRipTime(cue.Start), subRipTime(cue.End), cue.Text)
	}
	return file.Bytes()
}

func subRipTime(milliseconds int64) string {
	seconds := milliseconds / 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", seconds/3600, seconds/60%60, seconds%60, milliseconds%1000)
}
