package roland

import (
	"encoding/hex"
	"testing"
)

func selection(t *testing.T, c *Cache, mode string, part int, group string, number int) []string {
	t.Helper()
	msgs, err := c.Select(mode, part, group, number)
	if err != nil {
		t.Fatal(err)
	}
	var packets []string
	for _, msg := range msgs {
		packets = append(packets, hex.EncodeToString(msg))
	}
	return packets
}

func TestSelectingASoundChangesModeOnlyWhenNecessary(t *testing.T) {
	c := performance(t, replies(t))
	for _, tc := range []struct {
		name, mode, group string
		part, number      int
		want              []string
	}{
		{"same", "Performance", "USER", 0, 1, nil},
		{"same part", "Performance", "GM", 10, 2, nil},
		{"same inactive part", "Performance", "PR-B", 16, 9, nil},
		{"last performance", "Performance", "PR-B", 0, 32, []string{"f041106a12000000017f00f7"}},
		{"expansion", "Performance", "SR-JV80-11", 16, 255, []string{"f041106a1201001f02020b0f0e34f7"}},
		{"rhythm", "Performance", "USER", 10, 1, []string{"f041106a12010019020001000063f7"}},
		{"patch", "Patch", "PR-E", 0, 128, []string{"f041106a1200000000017ff7", "f041106a12000000020007070f61f7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expect(t, selection(t, c, tc.mode, tc.part, tc.group, tc.number), tc.want)
			expect(t, c.Matches("Performance", 0, "USER", 1), true)
		})
	}
}

func TestBlindSelectionUsesTheChosenIDOrTheFactoryDefault(t *testing.T) {
	expect(t, selection(t, New(0), "Performance", 0, "USER", 1), []string{"f041106a12000000000000f7", "f041106a1200000001007ff7"})
	expect(t, selection(t, New(32), "Patch", 0, "PR-A", 1), []string{"f0411f6a1200000000017ff7", "f0411f6a1200000002000300007bf7"})
}

func TestAPatchChangesOnlyAfterReadback(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	c.Next()
	c.Receive(r["patch"])
	expect(t, selection(t, c, "Patch", 0, "USER", 1), []string{"f041106a1200000002000100007df7"})
	expect(t, c.Matches("Patch", 0, "USER", 1), false)
	expect(t, c.Matches("Patch", 0, "USER", 22), true)
	c.Check(0)
	c.Receive(edit("00000000", 1, 0, 0, 1, 0, 0))
	expect(t, c.Matches("Patch", 0, "USER", 1), true)
	expect(t, c.Ready(), false)
}

func TestCheckOnePart(t *testing.T) {
	r := replies(t)
	c := performance(t, r)
	expect(t, c.Ready(), true)
	expect(t, hex.EncodeToString(c.Check(1)), "f041106a11010010000000001a55f7")
	expect(t, c.Receive(r["part2"]), Update{Heard: true})
	expect(t, c.Receive(r["part1"]), Update{Heard: true, Complete: true})
	expect(t, c.Matches("Performance", 1, "PR-E", 105), true)
	expect(t, c.Next(), nil)
}

func TestRefuseInvalidSelectionsBeforeSendingAModeChange(t *testing.T) {
	for _, tc := range []struct {
		name, mode, group string
		part, number      int
	}{
		{"GM mode", "GM", "GM", 0, 1},
		{"patch mode part", "Patch", "USER", 1, 1},
		{"part too low", "Performance", "USER", -1, 1},
		{"part too high", "Performance", "USER", 17, 1},
		{"performance group", "Performance", "PR-C", 0, 1},
		{"performance number", "Performance", "USER", 0, 33},
		{"zero", "Patch", "USER", 0, 0},
		{"patch number", "Patch", "GM", 0, 129},
		{"rhythm number", "Performance", "USER", 10, 3},
		{"expansion number", "Patch", "SR-JV80-01", 0, 256},
		{"expansion board", "Patch", "SR-JV80-128", 0, 1},
		{"unknown", "Patch", "XP-A", 0, 1},
		{"unknown performance", "Performance", "", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs, err := New(0).Select(tc.mode, tc.part, tc.group, tc.number)
			expect(t, msgs, nil)
			if err == nil {
				t.Fatal("selection accepted")
			}
		})
	}
}
