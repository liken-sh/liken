package main

// The pads beside the keys that a page shows all the time. The list of all keys has them
// too (padWords in pads.go).

// showPads names the pad beside each hint and the space bar. There is none while no pad
// works.
func (p *pages) showPads(f facts, page *picturedPage) {
	if f.padsLost {
		return
	}
	page.Pad = padWords(f.recorder, "space")
	for index := range page.Foot {
		keys := page.Foot[index].Keys
		if keys == "l" {
			// The usual pads have backspace, which does the same on this page.
			keys = "backspace"
		}
		if keys == "enter" && p.chords != nil {
			// The pad opens the songs all the same.
			continue
		}
		page.Foot[index].Pad = padWords(f.recorder, keys)
	}
}
