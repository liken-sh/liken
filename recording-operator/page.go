package main

// The page that is open on the screen, with its rows and its keys. The screen's
// README.md is the contract, and screen/testdata has an example of each page.

// The pages. People call the first one the live view.
const (
	pageMain  = "main"
	pageSongs = "songs"
	pageSong  = "song"

	// pageChords is the live view while somebody changes a bar of the chord loop. The
	// screen gets it as the live view.
	pageChords = "main chords"
)

// The kinds of a row.
const (
	rowInput   = "input"
	rowSong    = "song"
	rowSession = "session"
	rowClick   = "click"
	rowLayer   = "layer"
	rowNew     = "new"

	rowSequencer = "sequencer"
)

type picturedPage struct {
	Name string `json:"name"`
	// Header is nil on the live view.
	Header *picturedHeader `json:"header,omitempty"`
	// Taking means that somebody plays a take now, after its count-in.
	Taking bool           `json:"taking,omitempty"`
	Rows   []picturedRow  `json:"rows"`
	Chart  *picturedChart `json:"chart,omitempty"`
	Count  *picturedCount `json:"count,omitempty"`
	// Tempo is what the clock of the room would play while it stands. The line of the
	// clock then has its place already.
	Tempo string `json:"tempo,omitempty"`
	// Clock is there while the clock of the room runs, on the live view only.
	Clock *picturedClock `json:"clock,omitempty"`
	// Loop is the chord loop of the clock or what a song has in its place, on the live
	// view only.
	Loop *picturedLoop `json:"loop,omitempty"`
	// Pad says which pads do what the space bar does.
	Pad  string         `json:"pad,omitempty"`
	Foot []picturedHint `json:"foot"`
	Help []picturedHint `json:"help,omitempty"`
}

type picturedHeader struct {
	State string `json:"state"`
	Fact  string `json:"fact,omitempty"`
	Quiet bool   `json:"quiet,omitempty"`
	// Action is what the space bar does.
	Action string `json:"action,omitempty"`
}

type picturedRow struct {
	Kind  string   `json:"kind"`
	Cap   string   `json:"cap,omitempty"`
	Name  string   `json:"name"`
	Print []string `json:"print,omitempty"`
	// Caps are keys in the small print that change this row.
	Caps []string `json:"caps,omitempty"`
	Note string   `json:"note,omitempty"`
	// Tracks are the tracks of the line whose sound the row shows.
	Tracks []string `json:"tracks,omitempty"`
	// PlaysInto has the tracks with the sound of what a Sequencer plays, and Channel is
	// its MIDI channel there. The screen puts the row below the one of that sound. The
	// tracks are absent when the Studio has no such instrument.
	PlaysInto []string `json:"playsInto,omitempty"`
	Channel   int      `json:"channel,omitempty"`
	// Wave is what the screen asks GET /waves for. It changes when the sound
	// of the layer does.
	Wave string `json:"wave,omitempty"`
	// TakeFrom is where the take that is being played begins, in seconds of
	// the song.
	TakeFrom   *float64 `json:"takeFrom,omitempty"`
	Lit        bool     `json:"lit,omitempty"`
	Muted      bool     `json:"muted,omitempty"`
	Soloed     bool     `json:"soloed,omitempty"`
	Dim        bool     `json:"dim,omitempty"`
	ThrownAway bool     `json:"thrownAway,omitempty"`
	// Deleted means that somebody just deleted the layer, and Typing that they
	// type its name, with a cursor after it.
	Deleted bool `json:"deleted,omitempty"`
	Typing  bool `json:"typing,omitempty"`
}

// picturedChart is the whole song, with its times in seconds from its start.
type picturedChart struct {
	From       float64 `json:"from"`
	To         float64 `json:"to"`
	SampleRate int64   `json:"sampleRate"`
	// Position is what is heard at the time of the line, and Place where the
	// next take begins.
	Position float64         `json:"position"`
	Place    float64         `json:"place"`
	Runs     bool            `json:"runs,omitempty"`
	Places   []picturedPlace `json:"places"`
	Bars     *picturedBars   `json:"bars,omitempty"`
	// Chords has the chords of the song in their order.
	Chords []picturedSongChord `json:"chords,omitempty"`
}

// picturedSongChord has its place in seconds. Name is absent where something sounds whose name
// nobody knows.
type picturedSongChord struct {
	At   float64 `json:"at"`
	To   float64 `json:"to"`
	Name string  `json:"name,omitempty"`
}

type picturedPlace struct {
	At    float64 `json:"at"`
	Label string  `json:"label"`
}

// picturedBars has one bar line, and the time from one to the next.
type picturedBars struct {
	At      float64 `json:"at"`
	Seconds float64 `json:"seconds"`
}

type picturedCount struct {
	Number int    `json:"number"`
	Words  string `json:"words"`
	Dim    bool   `json:"dim,omitempty"`
}

type picturedHint struct {
	Keys string `json:"keys"`
	Does string `json:"does"`
	// Pad says which pads do the same.
	Pad string `json:"pad,omitempty"`
}
