package main

import (
	"testing"
)

func TestOneLanguageHasOneSpelling(t *testing.T) {
	tests := map[string]string{
		"en": "en", "eng": "en", "en-US": "en", "fre": "fr", "fra": "fr", "pt-BR": "pt", "zh-Hans": "zh",
		"chi": "zh", "fil": "fil", "und": "", "": "", "not a language": "",
	}
	for tag, want := range tests {
		t.Run(tag, func(t *testing.T) {
			if got := canonicalLanguage(tag); got != want {
				t.Errorf("canonicalLanguage(%q) = %q, want %q", tag, got, want)
			}
		})
	}
}
