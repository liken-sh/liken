package replica

// Protocol is the version of the messages and of the encoding of a row.
const Protocol = 1

// Message is what one copy sends to another. A question or a push has the
// token of the sender's link, and the answer repeats it. The answer also has
// the session of the copy that answers, so a receipt from before a peer
// restarted or lost its disk counts for nothing after it.
type Message struct {
	Session uint64 // of the sender
	// Number rises with each message of a session. Site says how the sender is now,
	// and an answer of a comparison waits for other messages, so an older message
	// can arrive after a later one.
	Number uint64
	Site   int64 // that the sender writes with now
	Token  uint64
	Body   Body
}

// Body is one of the types below.
type Body interface {
	kind() byte
	append([]byte) []byte
}

// Hello is the first message on a link.
type Hello struct {
	Protocol uint64
	// ForgottenBefore is reserved for the time before which a copy no longer
	// has the versions of deleted rows. It is zero in this protocol, because
	// a copy keeps them forever.
	ForgottenBefore int64
}

// Push has rows and lost records that the receiver might not have.
type Push struct {
	Chunk uint64
	// Through is the change counter of the read that found no more rows, or
	// zero. A push that stopped early does not have it, because a row that
	// was edited again has moved to a later counter.
	Through int64
	// Waited is whether a program waits, so the receiver should not collect
	// rows before it merges.
	Waited bool
	Rows   []Row
	Lost   []LostRecord
}

// Result is what became of one row of a push.
type Result byte

const (
	Held    Result = iota + 1 // the receiver has it, or a version that saw it
	Lost                      // a version that never saw it won, and there is a record
	Refused                   // the receiver does not know its table or a column
)

// Receipt answers a push after the sync. It has one result for each row.
type Receipt struct {
	Chunk   uint64
	Through int64
	Results []Result
}

// Announce says what the sender has on its disk, when nothing changed there for
// a moment. A receiver with the same fingerprints knows that the sender has
// everything that it has itself.
type Announce struct {
	Root Sum
	Lost Sum // of every lost record, whatever its day
}

// AskRoot starts a comparison.
type AskRoot struct {
	Request uint64
	Root    Sum
}

// TellRoot has nil Branches when the roots are equal.
type TellRoot struct {
	Request  uint64
	Branches *[256]Sum
	// LostFrom is the first day whose lost records the sender still keeps.
	LostFrom int64
	Days     []DaySum
	Whole    bool // State.Whole of the sender
	// Losses is how many times the sender lost something in this session. It can be
	// whole again before the comparison ends, and an answer in between lacks a row.
	Losses uint64
	// Moves is how many times in this session the place of a row changed in the
	// fingerprints of the sender. A leaf or a branch from before that can lack a row, and
	// so can the list of one. So a comparison with two different counts proves nothing.
	Moves uint64
}

// DaySum is the fingerprint of the lost records of a day.
type DaySum struct {
	Day int64
	Sum Sum
}

type AskLeaves struct {
	Request  uint64
	Branches []uint8
}

type TellLeaves struct {
	Request  uint64
	Branches []BranchLeaves
}

type BranchLeaves struct {
	Branch uint8
	Leaves [256]Sum
}

// AskVersions asks for the versions in some leaves. After is the last key
// that the sender has seen of the first leaf, or empty.
type AskVersions struct {
	Request uint64
	Leaves  []uint16
	After   []byte
}

// TellVersions answers for the first leaves of the question, as many as fit.
type TellVersions struct {
	Request uint64
	Leaves  []LeafVersions
}

// LeafVersions lists the rows of a leaf in the order of their encoded keys.
// More is whether others follow the last of them. The first leaf starts after
// the After of the question.
type LeafVersions struct {
	Leaf   uint16
	More   bool
	Listed []Listed
}

type AskRows struct {
	Request uint64
	Keys    []Key
}

// TellRows answers for the first Answered keys of the question. A row that
// the sender does not have, or that is damaged there, is not in Rows.
type TellRows struct {
	Request  uint64
	Answered int
	Rows     []Row
}

// AskLost asks for the lost records of a day, in the order of their
// checksums, starting after After.
type AskLost struct {
	Request uint64
	Day     int64
	After   Sum
}

// TellLost has the records with a checksum over the After of the question.
// More is whether others follow the last of them.
type TellLost struct {
	Request uint64
	Day     int64
	After   Sum
	Records []LostRecord
	More    bool
}
