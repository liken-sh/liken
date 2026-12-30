package main

// The pads beside the keys that a page shows all the time. The list of all keys has them
// too (padWords in pads.go).

// showPads names the pad beside each hint and the space bar. There is none while no pad
// works.
func (page *picturedPage) showPads(f facts) {
	if f.padsLost {
		return
	}
	page.Pad = padWords(f.recorder, "space")
	for index := range page.Foot {
		page.Foot[index].Pad = padWords(f.recorder, page.Foot[index].Keys)
	}
}
