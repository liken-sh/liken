package main

// themedialogue.go counts the lines of a subtitle file that speak of a theme.
// One line about Christmas says little, and thirty through the whole film say
// that the story happens then, so the count keeps how many lines there are
// and how far apart they are.

// How many equal parts of the running time the count divides a file into.
const dialogueTenths = 10

// What one subtitle file says about each theme of the calendar. A theme with
// no line has no entry.
type dialogueEvidence struct {
	// The version of the vocabulary the lines were counted with. A reader that
	// stores the count makes it again where this is before themeVocabularyVersion.
	Vocabulary int                       `yaml:"vocabulary"`
	Themes     map[string]dialogueSpread `yaml:"themes,omitempty"`
}

// The lines that name one theme, and in how many tenths of the running time.
type dialogueSpread struct {
	Lines  int `yaml:"lines"`
	Tenths int `yaml:"tenths"`
}

func (s dialogueSpread) points() int {
	switch {
	case s.Tenths >= 7 && s.Lines >= 12:
		return 4
	case s.Tenths >= 5 && s.Lines >= 8:
		return 3
	case s.Tenths >= 3 && s.Lines >= 5:
		return 2
	}
	return 0
}

// countDialogue reads the cues of one subtitle file. A song counts as well as
// a spoken line, because a carol on the radio is evidence too. The running
// time is the start of the last cue, because the subtitle file is all this
// reads.
func countDialogue(cues []subtitleCue) dialogueEvidence {
	evidence := dialogueEvidence{Vocabulary: themeVocabularyVersion}
	var end int64
	for _, cue := range cues {
		end = max(end, cue.span.Start)
	}
	if end <= 0 {
		return evidence
	}
	for _, season := range seasonThemes {
		var tenths [dialogueTenths]bool
		spread := dialogueSpread{}
		for _, cue := range cues {
			if _, held := season.phrases.find(cue.words); !held {
				continue
			}
			spread.Lines++
			tenth := min(cue.span.Start*dialogueTenths/end, dialogueTenths-1)
			if !tenths[tenth] {
				tenths[tenth] = true
				spread.Tenths++
			}
		}
		if spread.Lines == 0 {
			continue
		}
		if evidence.Themes == nil {
			evidence.Themes = map[string]dialogueSpread{}
		}
		evidence.Themes[season.theme] = spread
	}
	return evidence
}

// The widest spread that any subtitle file of the title has for one theme. A
// title can have a file in each language, and the vocabulary knows some
// languages better than others.
func bestSpread(files []dialogueEvidence, theme string) dialogueSpread {
	best := dialogueSpread{}
	for _, file := range files {
		spread := file.Themes[theme]
		if spread.Tenths > best.Tenths || spread.Tenths == best.Tenths && spread.Lines > best.Lines {
			best = spread
		}
	}
	return best
}
