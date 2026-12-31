package main

import (
	"fmt"
	"strings"
)

// The keys of each page, for TestWhatEveryKeyOfAPageAsksFor. A change of what a
// key does changes its line here, by hand. A list that several pages share has a
// name, and a page says how it differs: a line changes or adds a key, and an
// empty one takes it away.
//
// Every press is at the moment of the one before, so a second tap of b is the
// fastest tempo, and a place is the one of that moment.

// cantStart is what J and L say while the clock can't start.
const cantStart = "complaint=The clock can't start: the computer can't play to the mixer. Check that the mixer is on and that its USB cable is in"

const (
	unknownBar = "complaint=The screen doesn't know which bar plays. Try again in the next bar"
	noKeyboard = "complaint=The Recorder has no inputs for chords, so nobody hears yours. Press → to type them, or set spec.chords.inputs"
)

// The live view with its four inputs.
var mainPage = keyList{
	"/":     "help=true",
	"1":     "Mixer desk: inputs 9 muted=true",
	"2":     "Mixer desk: inputs 10 muted=true",
	"3":     "Mixer desk: inputs 3,4 muted=true",
	"4":     "Mixer desk: inputs 11 muted=true",
	"down":  "input=bass",
	"enter": "page=songs",
	"m":     "Mixer desk: inputs 9 muted=true",
	"space": "press the room",
	"up":    "nothing",
}

// The live view while a session is recorded, with the last input lit and muted.
var mainRecording = mainPage.with(keyList{
	"4":     "Mixer desk: inputs 11 muted=false",
	"down":  "nothing",
	"enter": "",
	"m":     "Mixer desk: inputs 11 muted=false",
	"up":    "input=overhead",
})

// The live view with a clock that stands, and with a click and drums that follow
// it.
var clockStands = mainPage.with(keyList{
	"5": "Sequencer click: {\"muted\":true}",
	"6": "Sequencer drums: {\"muted\":true}",
	// There are two styles, so shift+[ is the same as [.
	"[":       "Sequencer drums: {\"pattern\":\"medium-swing\"}",
	"]":       "Sequencer drums: {\"pattern\":\"half-time\"}",
	"shift+]": "Sequencer drums: {\"pattern\":\"medium-swing\"}",
	"j":       "Recorder: clock{\"startAt\":\"now\",\"stopImmediately\":null}",
	"left":    "page=main chords",
	"right":   "page=main chords",
}).with(teaches(1).after(startsClock))

// startsClock is what L and backspace do first while the clock stands.
const startsClock = "Recorder: clock{\"startAt\":\"now\",\"stopImmediately\":null}; "

// bandRuns is the clock of the whole band, at 100.
var bandRuns = clockRuns.with(clockAt100).with(bandKeys)

// teaches has L and backspace, which begin a loop of 4 bars with this bar.
func teaches(bar int) keyList {
	does := fmt.Sprintf(`Recorder: clock{"loop":{"bars":null,"begins":null,"learn":{"bar":%d,"heard":null,"length":4,"startAt":"then"},"off":null}}`, bar)
	return keyList{"l": does, "backspace": does}
}

// after says that each key does something else first.
func (k keyList) after(first string) keyList {
	keys := keyList{}
	for key, does := range k {
		keys[key] = first + does
	}
	return keys
}

const (
	fourBars  = `"Am","F","C G","G"`
	eightBars = `"Am7","D7","Gmaj7","Cmaj7","F#m7b5","B7","Em","Em E7"`
	someBars  = `"Am","Am","F","G","C","G","F","E"`
)

func loopIs(bars, off, learn string) string {
	return `Recorder: clock{"loop":{"bars":[` + bars + `],"begins":null,"learn":` + learn + `,"off":` + off + `}}`
}

// withBars has the keys of a page with a loop. L begins a loop of the same length with this bar.
func withBars(bars string, bar int) keyList {
	length := strings.Count(bars, ",") + 1
	teaches := loopIs(bars, "null", fmt.Sprintf(`{"bar":%d,"heard":null,"length":%d,"startAt":"then"}`, bar, length))
	return keyList{"l": teaches, "backspace": teaches, "shift+l": loopIs(bars, "true", "null")}
}

// stillOff is for a loop that is off, and stays off while somebody teaches a new one.
func (k keyList) stillOff() keyList {
	keys := keyList{}
	for key, does := range k {
		keys[key] = strings.Replace(does, `"off":null`, `"off":true`, 1)
	}
	return keys
}

// teachingKeys has the keys while somebody teaches a loop of four bars. heard has the bars so far.
func teachingKeys(heard string, others keyList) keyList {
	length := func(bars int) string {
		return fmt.Sprintf(`Recorder: clock{"loop":{"bars":null,"begins":null,"learn":{"bar":1,"heard":%s,"length":%d,"startAt":"then"},"off":null}}`, heard, bars)
	}
	return bandRuns.with(keyList{
		"b": "", "r": "", "esc": `Recorder: clock{"loop":null}`, "left": length(3), "right": length(5),
		"l": length(3), "backspace": length(3),
	}).with(others)
}

// chordWith is the open bar with F#m or Am in it. bar is its number, and saved the loop with it.
func chordWith(text string, bar int, saved string) keyList {
	letters := fieldWith("", nil)
	keys := keyList{}
	for name, does := range letters {
		next := text + strings.TrimPrefix(does, "text=")
		keys[name] = fmt.Sprintf("complaint=There is no chord %q. After the letter come #, b, m, 7, maj7, sus4, or dim, as in Am, F#m7, or C/E", next)
	}
	for _, letter := range []string{"1", "6", "7", "9", "a", "i", "m", "/"} {
		keys[letter] = "text=" + text + letter
	}
	write := `Recorder: clock{"loop":{"bars":["Am","F","C G","` + saved + `"],"begins":null,"learn":null,"off":null}}; `
	return keys.with(keyList{
		",": "text=" + text + " ", "backspace": "text=" + text[:len(text)-1], "esc": "page=main", "enter": write + "page=main",
		"left": write + fmt.Sprintf("bar=%d; text=C G", bar-1), "right": write + fmt.Sprintf("bar=%d; text=", bar+1),
		"space": write + "press the room; page=main",
		"j":     write + strings.TrimSuffix(startsClock, " ") + " page=main", "shift+j": "",
		"up": "nothing", "down": "nothing",
	})
}

// The same page while the clock runs, at 96.
var clockRuns = clockStands.with(keyList{
	"j":       "Recorder: clock{\"startAt\":null}",
	"-":       "Recorder: clock{\"beatsPerMinute\":95}",
	"=":       "Recorder: clock{\"beatsPerMinute\":97}",
	"shift+-": "Recorder: clock{\"beatsPerMinute\":86}",
	"shift+=": "Recorder: clock{\"beatsPerMinute\":106}",
	"b":       "clock taps=1",
	"r":       "Recorder: clock{\"beats\":3,\"unit\":4}",
}).with(teaches(6))

// The same page in a session, with a synthesizer, in 3/4. The drums are lit, and
// play their only waltz.
var clockRecording = clockRuns.with(teaches(8)).with(keyList{
	"5": "Mixer desk: inputs 13,14 muted=true",
	"6": "Sequencer click: {\"muted\":true}",
	"7": "Sequencer drums: {\"muted\":true}",
	"m": "Sequencer drums: {\"muted\":true}",
	"r": "Recorder: clock{\"beats\":6,\"beatsPerMinute\":192,\"unit\":8}",
	"[": "", "]": "", "shift+]": "", "enter": "",
	"down": "nothing", "up": "sequencer=click",
})

var clockAt100 = keyList{
	"-":       "Recorder: clock{\"beatsPerMinute\":99}",
	"=":       "Recorder: clock{\"beatsPerMinute\":101}",
	"shift+-": "Recorder: clock{\"beatsPerMinute\":90}",
	"shift+=": "Recorder: clock{\"beatsPerMinute\":110}",
}

// The keys of the tempo, for a song with a click at 100.
var tempoKeys = keyList{
	"-":       "player mix; Song: click.beatsPerMinute=99",
	"=":       "player mix; Song: click.beatsPerMinute=101",
	"shift+-": "player mix; Song: click.beatsPerMinute=90",
	"shift+=": "player mix; Song: click.beatsPerMinute=110",
	"b":       "lit=click; taps=1",
	"k":       "Song: click.countInBars=2; note=count-in: 2 bars",
	"r":       "player mix; Song: click.beats=3",
}

// A song at rest at its start, with one layer, guitar, lit and played once.
var atRest = tempoKeys.with(keyList{
	"/":           "help=true",
	"1":           "player mix; Song: layers.l1.muted=true",
	"backspace":   "create Recording for Song harbor; new layer soloed=false; waiting=true",
	"c":           "player mix; Song: click.muted=true",
	"delete":      "player load; player mix; Song: layers.l1.deleted=true; deleted row=l1",
	"down":        "nothing",
	"enter":       "player listen from 0.0; runs=listening",
	"esc":         "player unload; page=main",
	"f":           `Song: sections.B={"at":0,"letter":"B"}`,
	"i":           `player load; Song: layers.l1.name="bass" takes.t1.inputs=["bass"]`,
	"left":        "nothing",
	"m":           "player mix; Song: layers.l1.muted=true",
	"n":           "page=song harbor name l1",
	"right":       "place=2.4",
	"s":           "Song: layers.l1.soloed=true",
	"shift+right": "place=24.0",
	"space":       "create Recording for Song harbor; lit=new; new layer soloed=false; waiting=true",
	"up":          "lit=click",
	"x":           "player load; Song: takes.t1.thrownAway=true",
})

// A song at rest with the click lit, so no key changes a take.
var atRestClickLit = atRest.with(keyList{
	"b": "taps=1", "k": "Song: click.countInBars=2", "m": "player mix; Song: click.muted=true",
	"backspace": "", "delete": "", "i": "", "n": "", "s": "", "x": "",
	"up": "nothing", "down": "lit=l1",
})

// A song after two takes of the room, at the section chorus, with the row of guitar
// 2 lit.
var atSection = atRest.with(keyList{
	"2":           "player mix; Song: layers.l2.muted=true",
	"3":           "player mix; Song: layers.l3.muted=true",
	"backspace":   "player take from 21.6; new layer soloed=false; runs=take at 24.0",
	"delete":      "player load; player mix; Song: layers.l2.deleted=true; deleted row=l2",
	"down":        "lit=l3",
	"enter":       "player listen from 24.0; runs=listening",
	"esc":         "stop Recording desk-2026-12-21-200101",
	"f":           `Song: sections.A.name="bridge"`,
	"home":        "place=0.0",
	"i":           "",
	"left":        "place=21.6",
	"m":           "player mix; Song: layers.l2.muted=true",
	"n":           "page=song harbor name l2",
	"right":       "place=26.4",
	"s":           "player mix; Song: layers.l2.soloed=true",
	"shift+f":     "Song: sections=null",
	"shift+left":  "place=0.0",
	"shift+right": "place=47.4",
	"space":       "player take from 21.6; lit=new; new layer soloed=false; runs=take at 24.0",
	"up":          "lit=l1",
	"x":           "",
})

// Somebody listens at 3 seconds, with the row of guitar 2 lit.
var whileListening = tempoKeys.with(keyList{
	"/":           "help=true",
	"1":           "player mix; Song: layers.l1.muted=true",
	"2":           "player mix; Song: layers.l2.muted=true",
	"backspace":   "player stop; player take from -2.4; new layer soloed=false; runs=take at 0.0",
	"c":           "player mix; Song: click.muted=true",
	"delete":      "player load; player mix; Song: layers.l2.deleted=true; deleted row=l2",
	"down":        "nothing",
	"enter":       "player stop; runs=nothing",
	"esc":         "player stop; stop Recording desk-2026-12-21-200101; runs=nothing",
	"f":           `Song: sections.B={"at":115200,"letter":"B"}; place=2.4`,
	"home":        "player jump from 0.0",
	"i":           `player load; Song: layers.l2.name="bass" takes.t2.inputs=["bass"]`,
	"left":        "player jump from 2.4; place=2.4",
	"m":           "player mix; Song: layers.l2.muted=true",
	"right":       "player jump from 4.8; place=4.8",
	"s":           "player mix; Song: layers.l2.soloed=true",
	"shift+left":  "player jump from 0.0",
	"shift+right": "player jump from 24.0; place=24.0",
	"space":       "player stop; runs=nothing",
	"up":          "lit=l1",
	"x":           "player load; Song: takes.t2.thrownAway=true",
})

// A take of a new layer at 12 seconds, with its row lit.
var inTake = keyList{
	"/":         "help=true",
	"1":         "player mix; Song: layers.l1.muted=true",
	"backspace": "player load; player mix; player stop; player take from -2.4; Song: takes.t2.frames=604800; lit=l2",
	"c":         "player mix; Song: click.muted=true",
	"down":      "nothing",
	"m":         "Mixer desk: inputs 9 muted=true",
	"s":         "player mix; new layer soloed=true",
	"space":     "player load; player mix; player stop; Song: takes.t2.frames=604800; lit=l2; runs=nothing",
	"up":        "lit=l1",
}

// The first key of the tempo waits in the song of an old session, because nobody
// knows its layers.
const waitingClick = `player mix; new song: click={"beats":4,"beatsPerMinute":100,"countInBars":1,"muted":false,"unit":4}`

// An open field with a text in it. Each key that prints has its character here,
// without shift and with it. rest has what else works.
func fieldWith(text string, rest keyList) keyList {
	const (
		plain   = "`1234567890-=qwertyuiop[]\\asdfghjkl;'zxcvbnm,./"
		shifted = "~!@#$%^&*()_+QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM<>?"
	)
	keys := keyList{"space": "text=" + text + " "}
	for index, letter := range plain {
		keys[string(letter)] = "text=" + text + string(letter)
		keys["shift+"+string(letter)] = "text=" + text + shifted[index:index+1]
	}
	return keys.with(rest)
}

// A name can't get longer than this one.
const longestText = "the low rhythm guitar with the old amplifier, second microphone"

func fullField() keyList {
	keys := fieldWith("", keyList{"enter": "Song: layers.l2.name=\"" + longestText + "\"; page=song harbor", "esc": "page=song harbor"})
	for name := range keys {
		if name != "enter" && name != "esc" {
			keys[name] = "nothing"
		}
		if strings.HasPrefix(name, "shift+") {
			// It does nothing either, and is listed only when it differs.
			keys[name] = ""
		}
	}
	return keys.with(keyList{"backspace": "text=" + strings.TrimSuffix(longestText, "e")})
}

func keysOfThePages() map[string]keyList {
	return map[string]keyList{
		"main-ready":               mainPage,
		"main-help":                mainHelpKeys(),
		"main-help-pads":           mainHelpKeys(),
		"main-pads-lost":           mainPage,
		"main-mute-refused":        mainRefused(),
		"main-recording":           mainRecording,
		"main-recording-direct":    mainRecording.with(keyList{"s": "Mixer desk: inputs 17,18 muted=true"}),
		"main-split":               mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-chords":              mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-chords-form":         mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-chords-12-bars":      mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-chords-not-sure":     mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-chords-not-the-loop": clockStands.with(bandKeys).with(withBars(`"Dm","A7","Bb","C"`, 1).after(startsClock)).with(keyList{"shift+l": loopIs(`"Dm","A7","Bb","C"`, "true", "null")}),
		"main-direct":              mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=true"}),
		"main-clock-ready":         clockStands,
		"main-clock-cant-start":    clockStands.with(keyList{"j": cantStart, "l": cantStart, "backspace": cantStart}),
		"main-clock-starting":      clockStands.with(keyList{"j": ""}).with(teaches(1)),
		"main-clock-count-in":      clockRuns.with(clockAt100).with(teaches(1)),
		"main-clock-running":       clockRuns.with(keyList{"5": "Sequencer click: {\"muted\":false}"}),
		"main-clock-without-a-bar": clockRuns.with(keyList{"l": unknownBar, "backspace": unknownBar}),
		"main-clock-last-bar":      clockRuns.with(keyList{"j": "", "l": "", "backspace": ""}),
		"main-clock-help":          clockHelpKeys(),
		"main-clock-help-pads":     clockHelpKeys(),
		"main-clock-song":          clockRuns.with(clockAt100).with(keyList{"l": noKeyboard, "backspace": noKeyboard, "s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-clock-parts": clockRuns.with(keyList{
			"5": "Mixer desk: inputs 13,14 muted=true", "6": "Sequencer click: {\"muted\":true}", "7": "Sequencer drums: {\"muted\":true}",
		}),
		"main-clock-band-ready":        clockStands.with(bandKeys),
		"main-clock-loop-ready":        clockStands.with(bandKeys).with(withBars(fourBars, 1).after(startsClock)).with(keyList{"shift+l": loopIs(fourBars, "true", "null")}),
		"main-clock-loop":              bandRuns.with(withBars(fourBars, 7)),
		"main-clock-loop-off":          bandRuns.with(withBars(fourBars, 7).stillOff()).with(keyList{"shift+l": loopIs(fourBars, "null", "null")}),
		"main-clock-loop-8":            bandRuns.with(withBars(eightBars, 5)),
		"main-clock-loop-32":           bandRuns.with(withBars(someBars+","+someBars+","+someBars+","+someBars, 9)),
		"main-clock-loop-help":         helpOf(bandRuns.with(withBars(fourBars, 7))),
		"main-clock-loop-typing":       chordWith("F#m", 4, "F#m"),
		"main-clock-loop-wrong":        chordWith("Am", 4, "Am"),
		"main-clock-loop-taught-first": teachingKeys("null", keyList{"l": `Recorder: clock{"loop":null}`, "backspace": `Recorder: clock{"loop":null}`}),
		"main-clock-loop-taught":       teachingKeys(`["Am","F","C"]`, nil),
		"main-clock-band-count-in":     bandRuns.with(teaches(1)),
		"main-clock-band":              bandRuns.with(teaches(7)),
		"main-clock-crowded":           clockRuns.with(crowdedInputKeys()),
		"main-clock-bass-help": clockHelpKeys().with(keyList{
			"5": "Sequencer bass: {\"muted\":true}; help=false", "6": "Sequencer click: {\"muted\":true}; help=false", "7": "Sequencer drums: {\"muted\":true}; help=false",
			"[":       "Sequencer drums: {\"pattern\":\"medium-swing\"}; Sequencer bass: {\"pattern\":\"medium-swing\"}; help=false",
			"]":       "Sequencer drums: {\"pattern\":\"half-time\"}; Sequencer bass: {\"pattern\":\"half-time\"}; help=false",
			"shift+]": "Sequencer drums: {\"pattern\":\"medium-swing\"}; Sequencer bass: {\"pattern\":\"medium-swing\"}; help=false",
		}),
		"main-clock-no-pattern": clockRuns.with(teaches(9)).with(keyList{"[": "", "]": "", "shift+]": "", "r": "Recorder: clock{\"beats\":4,\"unit\":4}"}),
		"main-clock-recording":  clockRecording,
		"main-clock-not-ready": clockStands.with(keyList{
			"7": "Sequencer piano: {\"muted\":true}", "shift+]": "",
			"[": "Sequencer drums: {\"pattern\":\"slow-waltz\"}",
			"]": "Sequencer drums: {\"pattern\":\"slow-waltz\"}",
		}),
		"the live view with the parts of a song": mainPage.with(keyList{"b": "flip the part bass", "g": "flip the part guitar"}),
		"the live view with some mutes": {
			"/": "help=true", "enter": "page=songs", "space": "press the room",
			"1": "Mixer desk: inputs 10 muted=true", "2": "Mixer desk: inputs 11 muted=true",
			"m": "Mixer desk: inputs 10 muted=true", "up": "nothing", "down": "input=vocal",
		},
		"the live view without a mixer": {"/": "help=true", "enter": "page=songs", "space": "press the room"},

		"songs": {
			"/": "help=true", "esc": "page=main", "up": "choice=", "down": "choice=second-uid",
			"enter": "player load; player mix; page=song harbor",
			"n":     "page=songs name harbor-uid",
			"space": "player load; player mix; create Recording for Song harbor; page=song harbor",
		},
		"songs-no-layers": {
			"/": "help=true", "esc": "page=main", "up": "choice=", "down": "choice=second-uid",
			"enter": "player load; player mix; page=song harbor",
			"n":     "page=songs name harbor-uid",
			"space": "player load; player mix; create Recording for Song harbor; page=song harbor",
		},
		// The song stays closed, and the session opens.
		"songs-name": fieldWith("Harbor ", keyList{"enter": `Song: title="Harbor"; page=songs`, "backspace": "text=Harbor", "esc": "page=songs"}),
		"songs-name-session": fieldWith("Lantern Walk", keyList{
			"enter": "player load; player mix; page=song desk-2026-12-19-190100", "backspace": "text=Lantern Wal", "esc": "page=songs",
		}),
		"the songs while no session can start": {
			"/": "help=true", "esc": "page=main", "up": "choice=", "down": "nothing",
			"enter": "player load; player mix; page=song desk-2026-12-19-200000",
			"n":     "page=songs name session-uid",
		},
		"song-name-empty": fieldWith("", keyList{"enter": "page=song harbor", "backspace": "nothing", "esc": "page=song harbor"}),
		"song-name": fieldWith("rhythm gui", keyList{
			"enter": `Song: layers.l2.name="rhythm gui"; page=song harbor`, "backspace": "text=rhythm gu", "esc": "page=song harbor",
		}),
		"song-name-long": fullField(),

		"song-new": {
			"/":       "help=true",
			"-":       "player mix; new song: click.beatsPerMinute=99",
			"=":       "player mix; new song: click.beatsPerMinute=101",
			"b":       "taps=1",
			"c":       "player mix; new song: click.muted=true",
			"enter":   "player listen from 0.0; runs=listening",
			"esc":     "player unload; page=main",
			"k":       "new song: click.countInBars=2",
			"m":       "player mix; new song: click.muted=true",
			"r":       "player mix; new song: click.beats=3",
			"space":   "create Recording for Song desk-2026-12-21-200101; lit=new; new layer soloed=false; waiting=true",
			"shift+-": "player mix; new song: click.beatsPerMinute=90",
			"shift+=": "player mix; new song: click.beatsPerMinute=110",
		},
		"song-another-tempo": atRestClickLit.with(keyList{
			"-":       "player mix; Song: click.beatsPerMinute=95",
			"=":       "player mix; Song: click.beatsPerMinute=97",
			"shift+-": "player mix; Song: click.beatsPerMinute=86",
			"shift+=": "player mix; Song: click.beatsPerMinute=106",
			"g":       "player mix; Song: click.beatsPerMinute=100",
			"2":       "player mix; Song: layers.l2.muted=true",
			"right":   "place=2.5",
		}),
		"song-tapping":   atRestClickLit.with(keyList{"b": "player mix; Song: click.beatsPerMinute=240; taps=2"}),
		"song-help":      songHelpKeys(),
		"song-help-pads": songHelpKeys(),
		"song-layer-lit": atSection.with(keyList{
			"1": "player mix; Song: layers.l1.muted=false",
			"c": "player mix; Song: click.muted=false",
			"i": `player load; Song: layers.l2.name="overhead" takes.t5.inputs=["overhead-left","overhead-right"]`,
			"t": `player load; Song: layers.l2.take="t6"`,
			"x": `player load; Song: layers.l2.take="t6" takes.t5.thrownAway=true`,
		}),
		"song-between-takes": atSection.with(keyList{
			"backspace": "", "delete": "", "n": "", "s": "", "b": "taps=1", "k": "Song: click.countInBars=2",
			"down": "lit=l1", "up": "nothing", "m": "player mix; Song: click.muted=true",
		}),
		"song-nothing-heard": songNothingHeardKeys(),
		"a song without a tempo": atRest.with(keyList{
			"-":       `player mix; Song: click={"beats":4,"beatsPerMinute":100,"countInBars":1,"muted":false,"unit":4}`,
			"=":       `player mix; Song: click={"beats":4,"beatsPerMinute":100,"countInBars":1,"muted":false,"unit":4}`,
			"shift+-": "",
			"shift+=": "",
			"k":       "",
			"r":       "",
			"c":       "lit=click; note=no tempo yet: tap B",
			"f":       `Song: sections.B={"at":0,"letter":"B"}`,
			"right":   "place=1.0",
		}),
		"a song without a section": atRest.with(keyList{
			"f":           `Song: sections={"A":{"at":0,"letter":"A"}}`,
			"shift+right": "place=47.4",
		}),
		"a lit click, muted": atRestClickLit.with(keyList{
			"c": "player mix; Song: click.muted=false",
			"m": "player mix; Song: click.muted=false",
		}),
		// The one take is thrown away, so the song has nothing to move through.
		"a take thrown away": atRest.with(keyList{
			"enter": "", "f": "", "left": "", "right": "", "shift+right": "", "m": "", "s": "",
			"i": `Song: layers.l1.name="bass" takes.t1.inputs=["bass"]`,
			"x": "player load; Song: takes.t1.thrownAway=null",
		}),
		"no session can start": atRest.with(keyList{"backspace": "", "space": ""}),

		"a session whose sounds nobody knows": {
			"/": "help=true", "esc": "player unload; page=main", "b": "taps=1",
			"-": waitingClick, "=": waitingClick,
			"c": "note=no tempo yet: tap B", "m": "note=no tempo yet: tap B",
		},
		"song-layer-deleted": deletedRowKeys(),
		"song-session-unknown": {
			"/": "help=true", "esc": "player unload; page=main", "b": "taps=1",
			"-": waitingClick, "=": waitingClick,
			"c": "note=no tempo yet: tap B", "m": "note=no tempo yet: tap B",
		},
		"song-player-failed": {"/": "help=true", "esc": "player unload; page=main"},

		"somebody listens": whileListening,
		"somebody listens, with a layer lit": whileListening.with(keyList{
			"down": "lit=l2", "up": "lit=click",
			"delete": "player load; player mix; Song: layers.l1.deleted=true; deleted row=l1",
			"i":      `player load; Song: layers.l1.name="bass" takes.t1.inputs=["bass"]`,
			"m":      "player mix; Song: layers.l1.muted=true",
			"s":      "player mix; Song: layers.l1.soloed=true",
			"x":      "player load; Song: takes.t1.thrownAway=true",
		}),
		"somebody listens, with the click lit": whileListening.with(keyList{
			"b": "taps=1", "k": "Song: click.countInBars=2", "m": "player mix; Song: click.muted=true",
			"backspace": "", "delete": "", "i": "", "s": "", "x": "",
			"up": "nothing", "down": "lit=l1",
		}),
		"somebody listens to a layer with takes, at another tempo": whileListening.with(keyList{
			"-":           "player mix; Song: click.beatsPerMinute=98",
			"=":           "player mix; Song: click.beatsPerMinute=100",
			"shift+-":     "player mix; Song: click.beatsPerMinute=89",
			"shift+=":     "player mix; Song: click.beatsPerMinute=109",
			"g":           "player mix; Song: click.beatsPerMinute=100",
			"1":           "player mix; Song: layers.l1.muted=false",
			"3":           "player mix; Song: layers.l3.muted=true",
			"backspace":   "player stop; player take from 21.6; new layer soloed=false; runs=take at 24.0",
			"c":           "player mix; Song: click.muted=false",
			"down":        "lit=l3",
			"f":           `Song: sections.B={"at":1396364,"letter":"B"}; place=29.1`,
			"home":        "player jump from 0.0; place=0.0",
			"i":           `player load; Song: layers.l2.name="overhead" takes.t5.inputs=["overhead-left","overhead-right"]`,
			"left":        "player jump from 29.1; place=29.1",
			"right":       "player jump from 31.5; place=31.5",
			"shift+left":  "player jump from 24.0",
			"shift+right": "",
			"t":           `player load; Song: layers.l2.take="t6"`,
			"x":           `player load; Song: layers.l2.take="t6" takes.t5.thrownAway=true`,
		}),
		"song-listening": songListeningKeys(),

		"a take that waits": {
			"/": "help=true", "1": "player mix; Song: layers.l1.muted=true", "c": "player mix; Song: click.muted=true",
			"s": "new layer soloed=true", "space": "lit=l1; waiting=false",
		},
		"a new take that waits": {
			"/": "help=true", "1": "player mix; Song: layers.l1.muted=true", "c": "player mix; Song: click.muted=true",
			"m": "player mix; Song: layers.l1.muted=true", "s": "Song: layers.l1.soloed=true", "space": "waiting=false",
		},
		"a session that waits for its sounds": {"/": "help=true", "space": "waiting=false"},
		"song-starting": {
			"/": "help=true", "c": "player mix; new song: click.muted=true", "m": "Mixer desk: inputs 9 muted=true",
			"s": "new layer soloed=true", "space": "lit=click; waiting=false",
		},
		"song-count-in": {
			"/": "help=true", "backspace": "player stop; player take from -4.8", "c": "player mix; new song: click.muted=true",
			"down": "nothing", "up": "lit=click", "m": "Mixer desk: inputs 9 muted=true", "s": "new layer soloed=true",
			"space": "player stop; lit=click; runs=nothing",
		},
		"song-count-in-from-a-section": {
			"/": "help=true", "1": "player mix; Song: layers.l1.muted=true", "2": "player mix; Song: layers.l2.muted=true",
			"backspace": "player stop; player take from 21.6", "c": "player mix; Song: click.muted=false",
			"down": "nothing", "up": "lit=l2", "m": "Mixer desk: inputs 9 muted=true",
			"s": "player mix; new layer soloed=true", "space": "player stop; lit=l2; runs=nothing",
		},
		"song-lead-in": {
			"/": "help=true", "1": "player mix; Song: layers.l1.muted=true", "backspace": "player stop; player take from -4.0",
			"down": "nothing", "up": "lit=l1", "m": "Mixer desk: inputs 11 muted=true",
			"s": "player mix; new layer soloed=true", "space": "player stop; lit=l1; runs=nothing",
		},

		"song-take":        inTake,
		"song-interrupted": inTake,
		"song-take-help":   takeHelpKeys(),
		"a take with the click lit": inTake.with(keyList{
			"down": "lit=l1", "up": "nothing", "m": "player mix; Song: click.muted=true", "s": "",
		}),
		"a take with another layer lit": inTake.with(keyList{
			"down": "lit=new", "up": "lit=click",
			"m": "player mix; Song: layers.l1.muted=true", "s": "Song: layers.l1.soloed=true",
		}),
		"a take without its player": inTake.with(keyList{
			"backspace": "player load; player mix; player stop; Song: takes.t2.frames=844512; lit=l2; runs=nothing; waiting=true",
			"space":     "player load; player mix; player stop; Song: takes.t2.frames=844512; lit=l2; runs=nothing",
		}),
		"song-take-click-muted": {
			"/":         "help=true",
			"1":         "Song: layers.l1.muted=true",
			"2":         "Song: layers.l2.muted=true",
			"backspace": "player load; player mix; player stop; player take from -2.4; Song: takes.t3.frames=1497600; lit=l3",
			"c":         "player mix; Song: click.muted=false",
			"down":      "nothing",
			"up":        "lit=l2",
			"m":         "Mixer desk: inputs 11 muted=false",
			"s":         "joined=[]",
			"space":     "player load; player mix; player stop; Song: takes.t3.frames=1497600; lit=l3; runs=nothing",
		},
		"song-take-over": {
			"/":         "help=true",
			"1":         "player mix; Song: layers.l1.muted=true",
			"2":         "player mix; Song: layers.l2.muted=true",
			"backspace": "player load; player stop; player take from 21.6; Song: takes.t4.frames=187200",
			"c":         "player mix; Song: click.muted=true",
			"down":      "nothing",
			"up":        "lit=l1",
			"m":         "player mix; Song: layers.l2.muted=true",
			"s":         "Song: layers.l2.soloed=true",
			"space":     "player load; player stop; Song: takes.t4.frames=187200; runs=nothing",
		},
	}
}

// With the help open, a key closes it as well as doing its work, and esc only
// closes it.
func mainHelpKeys() keyList {
	return mainPage.with(keyList{
		"/": "help=false", "esc": "help=false", "up": "help=false",
		"1": "Mixer desk: inputs 9 muted=true; help=false", "2": "Mixer desk: inputs 10 muted=true; help=false",
		"3": "Mixer desk: inputs 3,4 muted=true; help=false", "4": "Mixer desk: inputs 11 muted=true; help=false",
		"down": "help=false; input=bass", "enter": "page=songs",
		"m": "Mixer desk: inputs 9 muted=true; help=false", "space": "press the room; help=false",
	})
}

// The keys of the rows of a whole band.
var bandKeys = keyList{
	"1": "Mixer desk: inputs 1 muted=true", "2": "Mixer desk: inputs 2 muted=false", "3": "Mixer desk: inputs 9 muted=true",
	"4": "Mixer desk: inputs 10,11,12 muted=true", "5": "Mixer desk: inputs 7,8 muted=true",
	"6": "Sequencer drums: {\"muted\":true}", "7": "Sequencer bass: {\"muted\":true}", "8": "Sequencer click: {\"muted\":false}",
	"m": "Mixer desk: inputs 1 muted=true", "down": "input=keyboard", "s": "Mixer desk: inputs 17,18 muted=true",
	"[":       "Sequencer drums: {\"pattern\":\"half-time\"}",
	"]":       "Sequencer drums: {\"pattern\":\"straight-eighths\"}; Sequencer bass: {\"pattern\":\"straight-eighths\"}",
	"shift+[": "Sequencer drums: {\"pattern\":\"straight-eighths\"}; Sequencer bass: {\"pattern\":\"straight-eighths\"}",
	"shift+]": "",
}

// Twelve more inputs come before the click and the drums.
func crowdedInputKeys() keyList {
	return keyList{
		"5": "Mixer desk: inputs kick muted=true", "6": "Mixer desk: inputs snare muted=true",
		"7": "Mixer desk: inputs tom-1 muted=true", "8": "Mixer desk: inputs tom-2 muted=true",
		"9": "Mixer desk: inputs tom-3 muted=true", "0": "Mixer desk: inputs ride muted=true",
		"shift+1": "Mixer desk: inputs room-1 muted=true", "shift+2": "Mixer desk: inputs room-2 muted=true",
		"shift+3": "Mixer desk: inputs piano muted=true", "shift+4": "Mixer desk: inputs organ muted=true",
		"shift+5": "Mixer desk: inputs acoustic muted=true", "shift+6": "Mixer desk: inputs talkback muted=true",
		"shift+7": "Sequencer click: {\"muted\":true}", "shift+8": "Sequencer drums: {\"muted\":true}",
	}
}

// The same for the clock.
func clockHelpKeys() keyList {
	return helpOf(clockRuns).with(mainHelpKeys())
}

// helpOf has the keys of a page while its help is open. Every key that does something closes it.
func helpOf(page keyList) keyList {
	keys := keyList{}
	for key, does := range page {
		if keys[key] = does + "; help=false"; strings.HasPrefix(does, "page=") {
			keys[key] = does
		}
	}
	return keys.with(keyList{"/": "help=false", "esc": "help=false", "up": "help=false", "down": "help=false; input=keyboard"})
}

// The bass can't be muted, and its key says why.
func mainRefused() keyList {
	refused := "complaint=Can't mute bass from here. It would silence the recording too"
	return mainPage.with(keyList{"2": refused, "m": refused, "down": "input=overhead", "up": "input=guitar"})
}

// Somebody just deleted guitar 2, at the start of the song. Any other key takes the
// row away, and does what the page showed for it.
func deletedRowKeys() keyList {
	const gone = "deleted row=; lit=l3"
	return keyList{
		"/": "help=true", "delete": "player load; player mix; Song: layers.l2.deleted=null; deleted row=",
		"down": gone, "up": "deleted row=; lit=l1", "left": gone, "shift+f": gone,
		"right": gone + "; place=2.4", "shift+right": gone + "; place=24.0",
		"1": "player mix; Song: layers.l1.muted=true; " + gone, "3": "player mix; Song: layers.l3.muted=true; " + gone,
		"-": "player mix; Song: click.beatsPerMinute=99; " + gone, "=": "player mix; Song: click.beatsPerMinute=101; " + gone,
		"shift+-": "player mix; Song: click.beatsPerMinute=90; " + gone, "shift+=": "player mix; Song: click.beatsPerMinute=110; " + gone,
		"b": "deleted row=; lit=click; taps=1", "c": "player mix; Song: click.muted=true; " + gone,
		"k": "Song: click.countInBars=2; " + gone + "; note=count-in: 2 bars", "r": "player mix; Song: click.beats=3; " + gone,
		"enter": "player listen from 0.0; " + gone + "; runs=listening",
		"esc":   "stop Recording desk-2026-12-21-200101; " + gone,
		"f":     `Song: sections.B={"at":0,"letter":"B"}; ` + gone,
		"space": "player take from -2.4; deleted row=; lit=new; new layer soloed=false; runs=take at 0.0",
	}
}

func songHelpKeys() keyList {
	return atRest.with(keyList{
		"/": "help=false", "esc": "help=false", "left": "help=false",
		"-": "player mix; Song: click.beatsPerMinute=99; help=false", "=": "player mix; Song: click.beatsPerMinute=101; help=false",
		"shift+-": "player mix; Song: click.beatsPerMinute=90; help=false", "shift+=": "player mix; Song: click.beatsPerMinute=110; help=false",
		"1": "player mix; Song: layers.l1.muted=true; help=false", "2": "player mix; Song: layers.l2.muted=true; help=false",
		"b":         "help=false; lit=click; taps=1",
		"backspace": "create Recording for Song harbor; help=false; new layer soloed=false; waiting=true",
		"c":         "player mix; Song: click.muted=true; help=false",
		"down":      "help=false; lit=l2", "up": "help=false; lit=click",
		"enter":       "player listen from 0.0; help=false; runs=listening",
		"delete":      "player load; player mix; Song: layers.l1.deleted=true; deleted row=l1; help=false",
		"f":           `Song: sections.B={"at":0,"letter":"B"}; help=false`,
		"i":           `player load; Song: layers.l1.name="bass" takes.t1.inputs=["bass"]; help=false`,
		"k":           "Song: click.countInBars=2; help=false; note=count-in: 2 bars",
		"m":           "player mix; Song: layers.l1.muted=true; help=false",
		"r":           "player mix; Song: click.beats=3; help=false",
		"right":       "help=false; place=2.4",
		"s":           "player mix; Song: layers.l1.soloed=true; help=false",
		"shift+f":     "help=false",
		"shift+right": "help=false; place=24.0",
		"space":       "create Recording for Song harbor; help=false; lit=new; new layer soloed=false; waiting=true",
		"x":           "player load; Song: takes.t1.thrownAway=true; help=false",
	})
}

// A take that nobody played in left a note, which any key takes away.
func songNothingHeardKeys() keyList {
	return atRest.with(keyList{
		"/": "help=true; note=",
		"-": "player mix; Song: click.beatsPerMinute=99; note=", "=": "player mix; Song: click.beatsPerMinute=101; note=",
		"shift+-": "player mix; Song: click.beatsPerMinute=90; note=", "shift+=": "player mix; Song: click.beatsPerMinute=110; note=",
		"1": "player mix; Song: layers.l1.muted=true; note=", "2": "player mix; Song: layers.l2.muted=true; note=",
		"b":         "lit=click; note=; taps=1",
		"backspace": "player take from -2.4; new layer soloed=false; note=; runs=take at 0.0",
		"c":         "player mix; Song: click.muted=true; note=",
		"down":      "note=", "left": "note=", "up": "lit=l1; note=",
		"enter":       "player listen from 0.0; note=; runs=listening",
		"esc":         "stop Recording desk-2026-12-21-200101; note=",
		"delete":      "player load; player mix; Song: layers.l2.deleted=true; deleted row=l2; note=",
		"f":           `Song: sections.B={"at":0,"letter":"B"}; note=`,
		"i":           `player load; Song: layers.l2.name="bass" takes.t2.inputs=["bass"]; note=`,
		"m":           "player mix; Song: layers.l2.muted=true; note=",
		"n":           "page=song harbor name l2",
		"r":           "player mix; Song: click.beats=3; note=",
		"right":       "note=; place=2.4",
		"s":           "player mix; Song: layers.l2.soloed=true; note=",
		"shift+f":     "note=",
		"shift+right": "note=; place=24.0",
		"space":       "player take from -2.4; lit=new; new layer soloed=false; note=; runs=take at 0.0",
		"x":           "player load; Song: takes.t2.thrownAway=true; note=",
	})
}

// Fourteen layers, so the digits go on with shift. Somebody listens at 74
// seconds, with the fourth layer lit.
func songListeningKeys() keyList {
	return whileListening.with(keyList{
		"0": "player mix; Song: layers.l10.muted=true",
		"3": "player mix; Song: layers.l3.muted=true", "4": "player mix; Song: layers.l4.muted=true",
		"5": "player mix; Song: layers.l5.muted=true", "6": "player mix; Song: layers.l6.muted=true",
		"7": "player mix; Song: layers.l7.muted=true", "8": "player mix; Song: layers.l8.muted=true",
		"9":       "player mix; Song: layers.l9.muted=true",
		"shift+1": "player mix; Song: layers.l11.muted=true", "shift+2": "player mix; Song: layers.l12.muted=true",
		"shift+3": "player mix; Song: layers.l13.muted=true", "shift+4": "player mix; Song: layers.l14.muted=true",
		"backspace":   "player stop; create Recording for Song harbor; new layer soloed=false; runs=nothing; waiting=true",
		"c":           "player mix; Song: click.muted=false",
		"delete":      "player load; player mix; Song: layers.l4.deleted=true; deleted row=l4",
		"down":        "lit=l5",
		"up":          "lit=l3",
		"esc":         "player stop; player unload; page=main",
		"f":           `Song: sections.C={"at":3571200,"letter":"C"}; place=74.4`,
		"home":        "player jump from 0.0; place=0.0",
		"i":           `player load; Song: layers.l4.name="guitar 6" takes.t4.inputs=["guitar"]`,
		"left":        "player jump from 72.0",
		"m":           "player mix; Song: layers.l4.muted=true",
		"right":       "player jump from 74.4; place=74.4",
		"s":           "player mix; Song: layers.l4.soloed=true",
		"shift+left":  "",
		"shift+right": "",
		"x":           "player load; Song: takes.t4.thrownAway=true",
	})
}

func takeHelpKeys() keyList {
	return inTake.with(keyList{
		"/": "help=false", "esc": "help=false", "down": "help=false", "up": "help=false; lit=l1",
		"1":         "player mix; Song: layers.l1.muted=true; help=false",
		"backspace": "player load; player mix; player stop; player take from -2.4; Song: takes.t2.frames=604800; help=false; lit=l2",
		"c":         "player mix; Song: click.muted=true; help=false",
		"m":         "Mixer desk: inputs 9 muted=true; help=false",
		"s":         "player mix; help=false; new layer soloed=true",
		"space":     "player load; player mix; player stop; Song: takes.t2.frames=604800; help=false; lit=l2; runs=nothing",
	})
}
