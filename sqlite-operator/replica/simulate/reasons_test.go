package simulate_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// verdict is what a person would say of an allowed case whose row it was.
type verdict string

const (
	right       verdict = "nothing is lost, and nothing false is said"
	wrongAnswer verdict = "an answer or an alert is wrong"
	loss        verdict = "an edit is gone"
)

// reasons has every case in which a property of the oracle says nothing. Most is
// how often one may be the only reason in floorHistories histories: a change that
// lets a reason cover more than before fails the test. A wrongAnswer or a loss
// belongs in docs/content/docs/concepts/promises-and-limits.md.
//
// The steps and the disk leave out some faults too:
//   - Damage takes data from one durable disk only: the victim. The promise is
//     for fewer lost disks than copies.
//   - The others notice that a node was removed before the next one goes. Two
//     copies that go in the same moment each count the disk of the other.
//   - No bit flips in a row that has no checksum yet and that never left its node,
//     because nothing can show it.
//   - The change counter does not go back and then up again over the number that
//     the agent last read. The store finds that, and not the copy.
var reasons = []struct {
	name    string
	most    int
	verdict verdict
	why     string
}{
	{"early-ack: a disk lies", 169, right,
		"The disk said that a sync was done, and then lost the edit in a power cut. The other copies have it."},
	{"early-ack: a new disk is not heard yet", 13, right,
		"The disk of a peer was erased a moment before the answer, and the node has not heard from its new agent."},
	{"early-ack: claimed after an old file came back", 10, loss,
		"Somebody copied an old file over a copy, and nobody noticed. A new edit has the number of an old one, and a version that saw the old one claims the new one too."},
	{"early-ack: expired", 40, wrongAnswer,
		"A program asks more than 30 days after its edit lost. The records are gone, and the answer is that the edit is durable."},
	{"early-ack: history was damaged", 10, loss,
		"A program wrote on top of a damaged history, and that edit claims this one, which its writer never saw. The other nodes replaced it and recorded nothing."},
	{"early-ack: it is still the row here, and a record of its loss was damaged", 10, right,
		"Another node has a record that the edit lost, and that one is damaged. The edit is still in its row on the node that answers, or that row was written on top of it."},
	{"early-ack: read again, and a peer lost its record", 10, right,
		"The program read its rows again after a new site, and then a later edit won. Such an answer names no row that lost. Damage took the record from a peer that had confirmed the edit, and this node has its own."},
	{"early-ack: read again, and its record is damaged here", 10, right,
		"The same, and damage took the record from this node before it reached another one. The alert DamagedLostRecord comes with the next scrub."},
	{"early-ack: the disk of another node lost the row", 10, right,
		"A peer had the edit when it confirmed it, and then its disk lost the row."},
	{"early-ack: told, and a peer lost its record", 10, right,
		"The answer names the row or counts the edit. Damage took the record of the edit from a peer that had confirmed it."},
	{"early-ack: told, and its record is damaged here", 20, right,
		"The answer names the row or counts the edit. Nobody can send the damaged record, so too few other disks have it."},
	{"early-ack: told, and the disk lost the row", 20, right,
		"The answer names the row or counts the edit. The disk of this node lost the version of the row, or the row too, so it could not send the edit."},
	{"false-alarm: an edit here has a damaged time", 10, wrongAnswer,
		"Damage made the time of a row earlier, and a program wrote on top of it. An older edit of the node then looks like one that its file does not have. The copy takes a new site, which does no harm."},
	{"false-alarm: forked", 155, right,
		"The file did go back in time. The alarm comes later than the oracle can accept for a file that nobody noticed."},
	{"false-alarm: a checksum was damaged", 600, right,
		"The fingerprints have the checksum that the disk had before. When it is another one now, nobody can tell whether the row is the same."},
	{"false-alarm: history was damaged", 25, wrongAnswer,
		"Damage in the history of a row looks like a file that went back in time. The copy takes a new site, which does no harm."},
	{"false-alarm: the disk lost the row", 10, wrongAnswer,
		"A peer has a later edit of this node than the file, because the disk lost the row. That looks like a file that went back in time. The copy takes a new site, which does no harm."},
	{"false-equal: damage took the row from the peer", 10, right,
		"The peer had the row when it answered, and an older whole version has replaced the damaged one since. The peer is not whole, so it compares again and gets the row back."},
	{"false-equal: expired", 13_796, right,
		"One node dropped a record after 30 days, a moment before the other."},
	{"false-equal: forked", 10, loss,
		"Somebody copied an old file over a copy, and nobody noticed. Two edits have the same number, and one of them is gone."},
	{"false-equal: history was damaged", 10, loss,
		"A program wrote on top of a damaged history. That can claim an edit which its writer never saw, or one on top of it."},
	{"false-equal: the contents were not damaged", 121, right,
		"A row with damage in its version alone became doubtful. The peer has the same contents under the true version."},
	{"false-equal: the disk lost the row", 40, right,
		"The peer still counts a row that its disk lost. The next start of its agent, or a comparison that differs there, finds it and brings the row back."},
	// 212 before the step early came, and 522 after it. That step cuts the power right after
	// messages arrived, and a disk that lies loses what it confirmed.
	// The step astray starts comparisons with every node: 560 without it, and 716 with it.
	{"false-equal: the peer lost its disk after its answer", 900, right,
		"The answer was true when the peer gave it."},
	{"false-equal: the record was damaged at the peer", 832, right,
		"The peer finds the damage at its next scrub, and then asks for the record."},
	{"false-equal: the row was damaged", 250, right,
		"The peer has the whole contents or the version that replaced them."},
	// 6 before the step slow, and 40 with it: it puts the damage inside a comparison.
	{"false-equal: the row was damaged since", 100, right,
		"The same, with damage that came during the comparison."},
	{"false-overwrite: a run of numbers lost", 5_500, wrongAnswer,
		"The answer names a row that the program did not lose. A version of that row lost whose history covers the numbers of the program, for edits of other rows, or was cut. The program reads the row again."},
	{"forgotten-unsent: the disk lost the row", 35, loss,
		"The disk lost an edit before another node had it, and nothing on the disk says that it was there."},
	// A row left, and its checksum was in the store or on the list then. After that, a
	// fault of the same disk took the checksum, and a bit of the row flipped.
	{"invented: a disk lied about the checksum", 10, loss,
		"A disk that lies lost the checksum in a power cut. Nobody can notice then that a bit of the row flipped. A node that still has the true contents keeps one of the two as a lost record, with the alert SameStamp. When each node has the damaged ones or a later edit, nobody is told. When the last list of the agent says that the row had a checksum, the alert Unchecked tells it."},
	{"invented: the checksum was in the newer file", 10, loss,
		"The same after somebody put an older file back. The checksum of the row was newer than that file. The agent knows that the file is an older one, so it drops its list."},
	{"invented: the checksum was in the newer file, and nobody noticed the older one", 10, loss,
		"The same when the agent did not notice the older file. When its last list says that the row had a checksum, the alert Unchecked tells it."},
	{"invented: the list with the checksum was lost", 10, loss,
		"The same after damage to the file in which the agent keeps the checksums that the store does not have yet. The alert Unchecked has the number of rows."},
	{"silent-change: an edit came during the event", 713, right,
		"The next event tells the programs of it."},
	{"silent-loss: claimed after an old file came back", 10, loss,
		"As for early-ack."},
	{"silent-loss: expired", 10, right,
		"The edit was durable, lost later, and its records are gone after 30 days."},
	{"stale-catch-up: claimed after an old file came back", 10, loss,
		"As for early-ack."},
	{"stale-catch-up: expired", 10, right,
		"The same, seen by a program that catches up, when the later edit in the row here is damaged."},
	{"stale-catch-up: it lost to the edit in the row", 10, right,
		"The edit was durable, and the node shows a later one. The record of the loss is on another node, or comes when the two meet."},
	// The step astray makes durable edits that lose: 1 without it, and 10 with it.
	{"stale-catch-up: its record was damaged", 25, right,
		"The row is right. Only the record of an edit that lost is damaged on this node."},
	{"stale-catch-up: the disk lost the row", 10, wrongAnswer,
		"The disk of this node lost the row, and the agent finds that at its next start or in a comparison that differs there."},
	{"stale-tree: a row is damaged", 137, right,
		"The fingerprint has the checksum of the true contents, on purpose."},
	{"stale-tree: a row waits for its seal", 10, right,
		"The old checksum is still in the fingerprint until the row has a new one."},
	{"stale-tree: the disk lost a row", 10, right,
		"The fingerprints still count a row that is gone, until the next start or a comparison that differs there."},
	{"unsafe-eviction: a disk lies", 10_000, right,
		"As for early-ack."},
	{"unsafe-eviction: a new disk is not heard yet", 214, right,
		"As for early-ack."},
	{"unsafe-eviction: a record was damaged", 10, right,
		"One disk has a damaged record that its next scrub finds. Another disk has it whole."},
	{"unsafe-eviction: damage took a durable edit from its writer", 10, right,
		"The writer found the damage and took a new site, and this node has not heard of that yet. This disk stays, so the edit has its copies but for the damaged one."},
	{"unsafe-eviction: damage took an edit that was not durable from its writer", 10, right,
		"The node that wrote the edit is connected. Damage took the row from its disk after it sent the row, and this node has not heard that yet. This node has the edit, and no program was told that it is durable."},
	{"unsafe-eviction: expired", 250, right,
		"A record that is due to go is on fewer nodes."},
	{"unsafe-eviction: the disk of another node lost the row", 10, right,
		"As for early-ack."},
	{"unsafe-eviction: the disk lost the row", 10, loss,
		"As for forgotten-unsent. Nobody can bring the edit back, so the node may go."},
	{"unsafe-eviction: its writer has it", 280, right,
		"The node that wrote the edit is connected, and sends it to the others itself."},
	{"unsafe-eviction: its writer lost its disk and is not heard yet", 10, right,
		"The disk of the writer was erased a moment before."},
	{"unsafe-eviction: the file of its writer went back and nobody noticed", 10, loss,
		"Somebody copied an old file over the copy that wrote the edit, and nobody noticed. The node is linked, and does not have the edit any more."},
	{"unsafe-removal: a disk lies", 80_389, right,
		"As for early-ack."},
	{"unsafe-removal: a new disk is not heard yet", 260, right,
		"As for early-ack. A person who removes this node in that moment takes the second disk away."},
	{"unsafe-removal: a record was damaged", 10, right,
		"As for unsafe-eviction."},
	{"unsafe-removal: damage took the row from another node", 10, right,
		"A peer had the row when it confirmed it. Then damage took it, and a power cut came before another node sent the row again. One damaged disk is what the promise allows, and the row is on another one."},
	{"unsafe-removal: expired", 2_262, right,
		"A record that is due to go is on fewer nodes."},
	{"unsafe-removal: the disk of another node lost the row", 10, right,
		"As for early-ack."},
	{"unsafe-removal: the disk lost the row", 10, loss,
		"As for forgotten-unsent."},
	{"untold-arrival: a peer lost the greater version and took the edit again", 10, right,
		"The peer had a greater version when the edit came first. Damage took that version, and the edit is the row there now. A node that hears of the loss and forgets to say so is hidden too, but only in these histories."},
	{"untold-arrival: expired", 25, wrongAnswer,
		"As for early-ack."},
	{"untold-arrival: one copy is enough", 10, wrongAnswer,
		"With one durable copy, the answer does not wait for another node. It cannot know that the edit lost there."},
	{"untold-arrival: the row here is built on it", 10, right,
		"The peers had a greater version, and the row on this node is a later edit on top of this one. The node has not heard that the later one lost, if it did."},
	{"untold-loss: forked", 25, loss,
		"As for false-equal."},
	{"untold-loss: history was damaged", 18, loss,
		"A program wrote on top of a damaged history. That can claim an edit which its writer never saw."},
	{"untold-loss: its record was damaged", 10, right,
		"The record is there and damaged. The scrub finds it."},
	// 873 before the steps early and slow came, and 2,039 with them, because more bits
	// flip. For each flipped bit it is 0.58, and it was 0.71.
	{"untold-loss: the row was damaged", 2_700, right,
		"A whole version replaced a damaged one. The alert Doubtful names the row."},
	{"untold-overwrite: an edit was made on a damaged version", 10, wrongAnswer,
		"Damage changed the history of a row, and a program wrote on top of it. The version no longer says that it was built on this edit."},
	{"untold-overwrite: claimed after an old file came back", 10, loss,
		"As for early-ack."},
	{"untold-overwrite: expired", 60, wrongAnswer,
		"As for early-ack. The first answer named the row, and the program asks again more than 30 days later."},
	{"went-back: an edit on damage", 10, right,
		"The edit has the damaged time of the row that it was written on, and lost. It has a record."},
	{"went-back: the row was damaged", 160, right,
		"The version with the damaged time is gone, and the true one is back."},
}

// file is the history that shows why a reason is needed.
func file(reason string) string {
	return filepath.Join("testdata", "reasons", strings.NewReplacer(",", "", ": ", "-", " ", "-").Replace(reason)+".json")
}

func TestEachReasonOfTheOracleIsNeeded(t *testing.T) {
	for _, r := range reasons {
		t.Run(r.name, func(t *testing.T) {
			history, err := simulate.Load(file(r.name))
			if err != nil {
				t.Fatal(err)
			}
			if w := simulate.Run(history, simulate.NewMemory); w.Failure != "" {
				t.Errorf("with the reason: %s", w.Failure)
			}
			property, _, _ := strings.Cut(r.name, ":")
			if w := simulate.RunWithout(r.name, history, simulate.NewMemory, nil); w.Kind() != property {
				t.Errorf("without the reason the history has the failure %q, want one of %s", w.Failure, property)
			}
		})
	}
}
