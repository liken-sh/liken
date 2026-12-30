package main

// The keys of each page, for TestWhatEveryKeyOfAPageAsksFor. A change of what a
// key does changes its line here, by hand. A list that several pages share has a
// name, and a page says how it differs: a line changes or adds a key, and an
// empty one takes it away.
//
// Every press is at the moment of the one before, so a second tap of b is the
// fastest tempo, and a place is the one of that moment.

// The main page with its four inputs.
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

// The main page while a session is recorded, with the last input lit and muted.
var mainRecording = mainPage.with(keyList{
	"4":     "Mixer desk: inputs 11 muted=false",
	"down":  "nothing",
	"enter": "",
	"m":     "Mixer desk: inputs 11 muted=false",
	"up":    "input=overhead",
})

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
	"down":        "nothing",
	"enter":       "player listen from 0.0; runs=listening",
	"esc":         "player unload; page=main",
	"f":           `Song: sections.B={"at":0,"letter":"B"}`,
	"i":           `player load; Song: layers.l1.name="bass" takes.t1.inputs=["bass"]`,
	"left":        "nothing",
	"m":           "player mix; Song: layers.l1.muted=true",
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
	"backspace": "", "i": "", "s": "", "x": "",
	"up": "nothing", "down": "lit=l1",
})

// A song after two takes of the room, at the flag chorus, with the row of guitar
// 2 lit.
var atFlag = atRest.with(keyList{
	"2":           "player mix; Song: layers.l2.muted=true",
	"3":           "player mix; Song: layers.l3.muted=true",
	"backspace":   "player take from 21.6; new layer soloed=false; runs=take at 24.0",
	"down":        "lit=l3",
	"enter":       "player listen from 24.0; runs=listening",
	"esc":         "stop Recording desk-2026-12-21-200101",
	"f":           "Song: sections=null",
	"home":        "place=0.0",
	"i":           "",
	"left":        "place=21.6",
	"m":           "player mix; Song: layers.l2.muted=true",
	"n":           `Song: sections.A.name="bridge"`,
	"right":       "place=26.4",
	"s":           "player mix; Song: layers.l2.soloed=true",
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

// The first key of the tempo makes the Song of a session, with a click.
const madeWithClick = `player mix; create Song; new song: click={"beats":4,"beatsPerMinute":100,"countInBars":1,"muted":false,"unit":4}`

func keysOfThePages() map[string]keyList {
	return map[string]keyList{
		"main-ready":                             mainPage,
		"main-help":                              mainHelpKeys(),
		"main-mute-refused":                      mainRefused(),
		"main-recording":                         mainRecording,
		"main-recording-direct":                  mainRecording.with(keyList{"s": "Mixer desk: inputs 17,18 muted=true"}),
		"main-split":                             mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=false"}),
		"main-direct":                            mainPage.with(keyList{"s": "Mixer desk: inputs 17,18 muted=true"}),
		"the main page with the parts of a song": mainPage.with(keyList{"b": "flip the part bass", "g": "flip the part guitar"}),
		"the main page with some mutes": {
			"/": "help=true", "enter": "page=songs", "space": "press the room",
			"1": "Mixer desk: inputs 10 muted=true", "2": "Mixer desk: inputs 11 muted=true",
			"m": "Mixer desk: inputs 10 muted=true", "up": "nothing", "down": "input=vocal",
		},
		"the main page without a mixer": {"/": "help=true", "enter": "page=songs", "space": "press the room"},

		"songs": {
			"/": "help=true", "esc": "page=main", "up": "choice=", "down": "choice=second-uid",
			"enter": "player load; player mix; page=song harbor",
			"space": "player load; player mix; create Recording for Song harbor; page=song harbor",
		},
		"the songs while no session can start": {
			"/": "help=true", "esc": "page=main", "up": "choice=", "down": "nothing",
			"enter": "player load; player mix; page=song desk-2026-12-19-200000",
		},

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
		"song-tapping": atRestClickLit.with(keyList{"b": "player mix; Song: click.beatsPerMinute=240; taps=2"}),
		"song-help":    songHelpKeys(),
		"song-layer-lit": atFlag.with(keyList{
			"1": "player mix; Song: layers.l1.muted=false",
			"c": "player mix; Song: click.muted=false",
			"i": `player load; Song: layers.l2.name="overhead" takes.t5.inputs=["overhead-left","overhead-right"]`,
			"t": `player load; Song: layers.l2.take="t6"`,
			"x": `player load; Song: layers.l2.take="t6" takes.t5.thrownAway=true`,
		}),
		"song-between-takes": atFlag.with(keyList{
			"backspace": "", "s": "", "b": "taps=1", "k": "Song: click.countInBars=2",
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
			"-": madeWithClick, "=": madeWithClick,
			"c": "note=no tempo yet: tap B", "m": "note=no tempo yet: tap B",
		},
		"song-player-failed": {"/": "help=true", "esc": "player unload; page=main"},

		"somebody listens": whileListening,
		"somebody listens, with a layer lit": whileListening.with(keyList{
			"down": "lit=l2", "up": "lit=click",
			"i": `player load; Song: layers.l1.name="bass" takes.t1.inputs=["bass"]`,
			"m": "player mix; Song: layers.l1.muted=true",
			"s": "player mix; Song: layers.l1.soloed=true",
			"x": "player load; Song: takes.t1.thrownAway=true",
		}),
		"somebody listens, with the click lit": whileListening.with(keyList{
			"b": "taps=1", "k": "Song: click.countInBars=2", "m": "player mix; Song: click.muted=true",
			"backspace": "", "i": "", "s": "", "x": "",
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
		"song-count-in-from-a-flag": {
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

// The bass can't be muted, and its key says why.
func mainRefused() keyList {
	refused := "complaint=Can't mute bass from here. It would silence the recording too"
	return mainPage.with(keyList{"2": refused, "m": refused, "down": "input=overhead", "up": "input=guitar"})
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
		"f":           `Song: sections.B={"at":0,"letter":"B"}; help=false`,
		"i":           `player load; Song: layers.l1.name="bass" takes.t1.inputs=["bass"]; help=false`,
		"k":           "Song: click.countInBars=2; help=false; note=count-in: 2 bars",
		"m":           "player mix; Song: layers.l1.muted=true; help=false",
		"r":           "player mix; Song: click.beats=3; help=false",
		"right":       "help=false; place=2.4",
		"s":           "player mix; Song: layers.l1.soloed=true; help=false",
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
		"f":           `Song: sections.B={"at":0,"letter":"B"}; note=`,
		"i":           `player load; Song: layers.l2.name="bass" takes.t2.inputs=["bass"]; note=`,
		"m":           "player mix; Song: layers.l2.muted=true; note=",
		"r":           "player mix; Song: click.beats=3; note=",
		"right":       "note=; place=2.4",
		"s":           "player mix; Song: layers.l2.soloed=true; note=",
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
