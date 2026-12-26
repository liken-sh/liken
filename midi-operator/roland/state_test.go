package roland

import (
	"encoding/hex"
	"fmt"
	"testing"
)

func TestPatchAndSystemSettings(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	expect(t, c.Receive(r["system"]), Update{Heard: true, Complete: true})
	expect(t, hex.EncodeToString(c.Next()), "f041106a11030000000000000c71f7")
	expect(t, c.Receive(r["patch"]), Update{Heard: true, Complete: true})
	expect(t, c.Next(), nil)
	expect(t, c.State(), State{
		DeviceID: 17, Mode: "Patch",
		Selection: &Sound{Group: "USER", Number: 22, Name: "Warm Piano", Channel: 1},
		Roland: &Settings{DeviceID: 17, ControlChannel: 16, Tempo: 120,
			ClockSource: "Internal", Effects: true, Chorus: true, Reverb: true},
	})
}

func TestPerformanceListsOnlyReceivingPartsIncludingRhythm(t *testing.T) {
	c := performance(t, replies(t))
	s := c.State()
	expect(t, s.Mode, "Performance")
	expect(t, s.Selection, &Sound{Group: "USER", Number: 1, Name: "Harbor Set"})
	expect(t, s.Parts, []Part{
		{Number: 1, Channel: 1, Level: 127, Pan: -15, Output: "Patch", Patch: &Sound{Group: "PR-E", Number: 105, Name: "Lime Chimes"}},
		{Number: 2, Channel: 1, Level: 127, Pan: 15, Output: "Patch", Patch: &Sound{Group: "PR-C", Number: 93, Name: "Slate Reed"}},
		{Number: 10, Channel: 10, Level: 100, Output: "Patch", RhythmSet: &Sound{Group: "GM", Number: 2, Name: "Room Kit"}},
	})
}

func TestAllPartsReadWaitsForEveryAddress(t *testing.T) {
	r := replies(t)
	c := readingParts(t, r)
	for i := 16; i > 1; i-- {
		expect(t, c.Receive(r[fmt.Sprintf("part%d", i)]), Update{Heard: true})
	}
	expect(t, c.Receive(r["part16"]), Update{Heard: true})
	expect(t, c.Receive(edit("01001006", 42)), Update{Heard: true})
	expect(t, c.Next(), nil)
	expect(t, c.Receive(r["part1"]), Update{Heard: true, Complete: true})
}

func TestPartEditsNeedOnlyMissingNames(t *testing.T) {
	r := replies(t)
	c := performance(t, r)
	c.Receive(edit("01001006", 42, 0))
	c.Receive(edit("0100100a", 3))
	c.Receive(edit("02000002", 'v'))
	c.Receive(edit("01001100", 0))
	c.Receive(edit("02001032", 10))
	part := c.State().Parts[0]
	expect(t, part, Part{Number: 1, Channel: 1, Level: 42, Pan: -64, Output: "Direct2", Patch: &Sound{Group: "PR-E", Number: 105, Name: "Live Chimes"}})
	expect(t, len(c.State().Parts), 2)
	expect(t, c.Next(), nil)
	c.Receive(edit("01001200", 1))
	expect(t, hex.EncodeToString(c.Next()), "f041106a11020200000000000c70f7")
	c.Receive(r["name3"])
	expect(t, c.State().Parts[1].Patch.Name, "Mica Bass")
	c.Receive(edit("01001002", 2, 11, 15, 14))
	expect(t, c.State().Parts[0].Patch, &Sound{Group: "SR-JV80-11", Number: 255})
	expect(t, hex.EncodeToString(c.Next()), "f041106a11020000000000000c72f7")
}

func TestSystemAndPatchEdits(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	c.Next()
	c.Receive(r["patch"])
	c.Receive(edit("00000008", 0, 1, 0))
	c.Receive(edit("0000000c", 1))
	c.Receive(edit("0000001c", 16, 15))
	c.Receive(edit("00000060", 15, 10))
	expect(t, c.State().Roland, &Settings{DeviceID: 17, Chorus: true, ClockSource: "MIDI", Tempo: 250})
	expect(t, c.State().Selection.Channel, 16)
	expect(t, hex.EncodeToString(c.Check(0)), "f041106a1100000000000000067af7")
	expect(t, c.Receive(r["selection"]), Update{Heard: true, Complete: true})
	expect(t, c.Next(), nil)
	c.Receive(edit("00000002", 0, 3, 7, 15))
	expect(t, c.State().Selection, &Sound{Group: "PR-A", Number: 128, Channel: 16})
	expect(t, hex.EncodeToString(c.Next()), "f041106a11030000000000000c71f7")
}

func TestSelectionCheckDropsTheOldPerformance(t *testing.T) {
	r := replies(t)
	c := performance(t, r)
	c.Check(0)
	expect(t, c.Receive(edit("00000000", 0, 127, 0, 1, 1, 5)), Update{Heard: true, Complete: true, PerformanceChanged: true})
	expect(t, c.State().Selection, &Sound{Group: "PR-B", Number: 32})
	expect(t, c.State().Parts, nil)
	expect(t, hex.EncodeToString(c.Next()), "f041106a11010000000000000c73f7")
}

func TestGMHasNoSelectionOrParts(t *testing.T) {
	c := performance(t, replies(t))
	c.Receive(edit("00000000", 2))
	expect(t, c.State().Mode, "GM")
	expect(t, c.State().Selection, nil)
	expect(t, c.State().Parts, nil)
	expect(t, c.Next(), nil)
}

func TestSelectionChangeDuringANameRead(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	c.Next()
	c.Receive(edit("00000002", 0, 3, 0, 1))
	expect(t, c.Receive(r["patch"]), Update{Heard: true, Complete: true})
	expect(t, c.State().Selection.Name, "")
	expect(t, hex.EncodeToString(c.Next()), "f041106a11030000000000000c71f7")
}

func TestNewPerformanceDuringPartsRead(t *testing.T) {
	r := replies(t)
	c := readingParts(t, r)
	c.Receive(r["part1"])
	expect(t, c.Receive(edit("00000001", 64)), Update{Heard: true, PerformanceChanged: true})
	for i := 2; i <= 16; i++ {
		expect(t, c.Receive(r[fmt.Sprintf("part%d", i)]), Update{Heard: true, Complete: i == 16})
	}
	expect(t, c.State().Parts, nil)
	expect(t, hex.EncodeToString(c.Next()), "f041106a11010000000000000c73f7")
	c.Receive(r["performance"])
	expect(t, hex.EncodeToString(c.Next()), "f041106a110100100000000f1a46f7")
}

func TestSelectingAnotherPartPatchDuringTheNameRead(t *testing.T) {
	r := replies(t)
	c := performance(t, r)
	c.Receive(edit("01001002", 0, 3, 0, 1))
	c.Next()
	c.Receive(edit("01001002", 0, 3, 0, 2))
	expect(t, c.Receive(r["name1"]), Update{Heard: true, Complete: true})
	expect(t, c.State().Parts[0].Patch, &Sound{Group: "PR-A", Number: 3})
	expect(t, hex.EncodeToString(c.Next()), "f041106a11020000000000000c72f7")
}

func TestNameBeforeTheReply(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	c.Receive(edit("03000004", 'A'))
	c.Receive(edit("0300000c", 6))
	expect(t, c.Ready(), false)
	expect(t, hex.EncodeToString(c.Next()), "f041106a11030000000000000c71f7")
	c.Receive(r["patch"])
	c.Receive(r["performance"])
	expect(t, c.State().Selection.Name, "Warm Piano")
}

func TestModeCheckDiscoversTheNewSounds(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	c.Next()
	c.Receive(r["patch"])
	c.Check(0)
	expect(t, c.Receive(edit("00000000", 0, 64, 0, 1, 1, 5)), Update{Heard: true, Complete: true, PerformanceChanged: true})
	expect(t, c.Ready(), false)
	expect(t, c.Matches("Performance", 1, "PR-E", 105), false)
	expect(t, hex.EncodeToString(c.Next()), "f041106a11010000000000000c73f7")
	c.Receive(r["performance"])
	expect(t, hex.EncodeToString(c.Next()), "f041106a110100100000000f1a46f7")
}
