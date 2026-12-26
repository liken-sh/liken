package sqlite

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const (
	// SafeToRemove says that the disk of the copy can go.
	SafeToRemove = "SafeToRemove"
	// SafeToEvict says that the copy can be away for a while, and its disk
	// stays. A pod that mounts the copy does not matter for this.
	SafeToEvict = "SafeToEvict"
	Damaged     = "Damaged"
	// CaughtUp is false while a program waits for a durable copy on a node
	// that does not answer.
	CaughtUp = "CaughtUp"
	DiskFull = "DiskFull"
	// DiskFailed stays true for a day after the last error, because the copy can
	// work until something reads the bad page again.
	DiskFailed = "DiskFailed"
)

// Mounted is the reason of SafeToRemove while a pod can write to the copy.
const Mounted = "Mounted"

// Repairing is the reason of Ready, SafeToRemove, and SafeToEvict from the
// moment that the agent finds the file damaged until the copy is open again.
const Repairing = "Repairing"

// DamagedFileNotKept is the reason of Damaged, SafeToRemove, and SafeToEvict while
// the file is damaged and the agent has no place for a copy of it. The agent then
// changes nothing, and waits for a person.
const DamagedFileNotKept = "DamagedFileNotKept"

// FileDamaged is the reason of the same conditions while the agent has a copy of the
// damaged file, and the disk does not let it make the file again.
const FileDamaged = "FileDamaged"

// CopyName is the name for the copy of a Database on a node. A name has at
// most 253 bytes, and a Database and a Node can have as many each.
//
// Two pairs can give the same name, such as a-b with c and a with b-c. Then
// the second copy has the name of LongCopyName. So the name says nothing
// about an object: IsFor does.
func CopyName(database, node string) string {
	if name := database + "-" + node; len(name) <= 253 {
		return name
	}
	return LongCopyName(database, node)
}

// LongCopyName ends in a hash of both names.
func LongCopyName(database, node string) string {
	sum := sha256.Sum256([]byte(database + "/" + node))
	readable := strings.TrimRight((database + "-" + node)[:min(len(database)+len(node)+1, 228)], "-.")
	return fmt.Sprintf("%s-%x", readable, sum[:12])
}

type DatabaseCopy struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata"`
	Spec            DatabaseCopySpec   `json:"spec"`
	Status          DatabaseCopyStatus `json:"status,omitzero"`
}

func (c *DatabaseCopy) GetObjectMeta() memo.Meta { return &c.ObjectMeta }

// IsFor reports whether the object is about the copy of this Database on this
// node, and not of an earlier Database with the same name.
func (c *DatabaseCopy) IsFor(database types.UID, node string) bool {
	owner := meta.GetControllerOf(c)
	return owner != nil && owner.UID == database && c.Spec.Node == node
}

// CanBeAway reports whether the agent of the copy says that it is SafeToEvict.
func (c *DatabaseCopy) CanBeAway() bool {
	safe, known := conditions.Find(c.Status.Conditions, SafeToEvict)
	return known && safe.Status == conditions.True
}

// IsRepairing reports whether the agent of the copy repairs its file. It reads
// SafeToEvict, because Ready changes its reason between two tries.
func (c *DatabaseCopy) IsRepairing() bool {
	safe, known := conditions.Find(c.Status.Conditions, SafeToEvict)
	return known && safe.Status == conditions.False && safe.Reason == Repairing
}

// WaitsForPerson reports whether the copy stays closed until a person repairs the disk
// or makes room. SafeToEvict has the name of the condition that says what to do, or a
// reason of Damaged.
func (c *DatabaseCopy) WaitsForPerson() bool {
	safe, known := conditions.Find(c.Status.Conditions, SafeToEvict)
	return known && safe.Status == conditions.False && slices.Contains([]string{DamagedFileNotKept, FileDamaged, DiskFull, DiskFailed}, safe.Reason)
}

// Behind is what the condition CaughtUp says while the copy waits for other durable
// copies.
func (c *DatabaseCopy) Behind() string {
	if caught, known := conditions.Find(c.Status.Conditions, CaughtUp); known && caught.Status == conditions.False {
		return caught.Message
	}
	return ""
}

// DeletedBefore is the reason of a true SafeToRemove when somebody deleted the
// object at a time at which the copy could not go.
const DeletedBefore = "DeletedBefore"

// IsUnwanted reports whether the operator finishes that deletion.
func (c *DatabaseCopy) IsUnwanted() bool {
	safe, known := conditions.Find(c.Status.Conditions, SafeToRemove)
	return known && safe.Status == conditions.True && safe.Reason == DeletedBefore
}

type DatabaseCopySpec struct {
	Node string `json:"node"`
	// DatabaseUID selects the copies of one Database in a list. The owner
	// reference has it too, and no list can select by that.
	DatabaseUID types.UID `json:"databaseUID"`
}

type DatabaseCopyStatus struct {
	UnsentEdits      int64        `json:"unsentEdits"`
	OldestUnsentEdit *meta.Time   `json:"oldestUnsentEdit,omitempty"`
	Comparisons      []Comparison `json:"comparisons,omitempty"`
	LostEdits        int64        `json:"lostEdits"`
	// PageSize is that of the file now, which can differ from the one of the Database.
	PageSize   int32       `json:"pageSize,omitempty"`
	Conditions []Condition `json:"conditions,omitempty"`
}

type Comparison struct {
	Peer          string    `json:"peer"`
	FinishedAt    meta.Time `json:"finishedAt"`
	DifferingRows int64     `json:"differingRows"`
	// Complete is false when a row was left out, because it is damaged or
	// one of the two copies has no schema for it.
	Complete bool `json:"complete"`
}
