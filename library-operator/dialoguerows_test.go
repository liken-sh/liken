package main

import (
	"slices"
	"testing"
)

func TestTheSubtitleFileThatIsTheTextOfAVideo(t *testing.T) {
	const film, longer = "A/Quiet Harbor.mkv", "A/Quiet Harbor.Extended.mkv"
	video := func(path string) fileRow {
		return fileRow{Library: arrivalLibrary, Path: path, Type: fileTypeVideo, Role: fileRolePrimary}
	}
	subtitle := func(path, language, role string) fileRow {
		return fileRow{Library: arrivalLibrary, Path: path, Type: fileTypeSubtitle, Language: language, Role: role, Modified: 7}
	}
	row := func(path, language, text string) dialogueRow {
		return dialogueRow{Library: arrivalLibrary, Path: path, Language: language, Text: text,
			Source: dialogueFromSidecar, Modified: 7}
	}
	tests := []struct {
		name  string
		files []fileRow
		want  []dialogueRow
	}{
		{name: "one for each language", files: []fileRow{video(film),
			subtitle("A/Quiet Harbor.en.srt", "en", fileRoleFull), subtitle("A/Quiet Harbor.spa.srt", "spa", fileRoleFull)},
			want: []dialogueRow{row(film, "en", "A/Quiet Harbor.en.srt"), row(film, "es", "A/Quiet Harbor.spa.srt")}},
		{name: "the full one before the one with sounds", files: []fileRow{video(film),
			subtitle("A/Quiet Harbor.en.sdh.srt", "en", fileRoleSDH), subtitle("A/Quiet Harbor.eng.srt", "eng", fileRoleFull)},
			want: []dialogueRow{row(film, "en", "A/Quiet Harbor.eng.srt")}},
		{name: "the one with sounds where it is alone", files: []fileRow{video(film),
			subtitle("A/Quiet Harbor.en.sdh.srt", "en", fileRoleSDH)},
			want: []dialogueRow{row(film, "en", "A/Quiet Harbor.en.sdh.srt")}},
		{name: "a file that names no language", files: []fileRow{video(film), subtitle("A/Quiet Harbor.srt", "", fileRoleFull)},
			want: []dialogueRow{row(film, "", "A/Quiet Harbor.srt")}},
		{name: "the least path of two that are alike", files: []fileRow{video(film),
			subtitle("A/Quiet Harbor.eng.srt", "eng", fileRoleFull), subtitle("A/Quiet Harbor.en.srt", "en", fileRoleFull)},
			want: []dialogueRow{row(film, "en", "A/Quiet Harbor.en.srt")}},
		{name: "the video with the longer name", files: []fileRow{video(film), video(longer),
			subtitle("A/Quiet Harbor.Extended.en.srt", "en", fileRoleFull)},
			want: []dialogueRow{row(longer, "en", "A/Quiet Harbor.Extended.en.srt")}},
		{name: "never a forced one", files: []fileRow{video(film), subtitle("A/Quiet Harbor.en.forced.srt", "en", fileRoleForced)}},
		{name: "never a commentary", files: []fileRow{video(film),
			subtitle("A/Quiet Harbor.Commentary.en.srt", "en", fileRoleFull)}},
		{name: "never a format a screen does not read", files: []fileRow{video(film), subtitle("A/Quiet Harbor.en.ass", "en", fileRoleFull)}},
		{name: "never the file of another video", files: []fileRow{video(film), subtitle("A/Quiet Harbour.en.srt", "en", fileRoleFull)}},
		{name: "never the file of a folder with no main video", files: []fileRow{video(film), subtitle("B/Quiet Harbor.en.srt", "en", fileRoleFull)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := sidecarTexts(test.files); !slices.Equal(got, test.want) {
				t.Errorf("rows = %+v, want %+v", got, test.want)
			}
		})
	}
}

// dialogueRowsOf reads the table back, in key order.
func dialogueRowsOf(t *testing.T, agent *sqliteAgent) []dialogueRow {
	t.Helper()
	rows, err := agent.db.Query(`SELECT library, path, language, text, source, modified FROM dialogue ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var held []dialogueRow
	for rows.Next() {
		var row dialogueRow
		if err := rows.Scan(&row.Library, &row.Path, &row.Language, &row.Text, &row.Source, &row.Modified); err != nil {
			t.Fatal(err)
		}
		held = append(held, row)
	}
	return held
}

func TestTheTextsOfAVideoAreOneSet(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	files := []fileRow{{Library: arrivalLibrary, Path: "A/a.mkv", Type: fileTypeVideo}}
	english := dialogueRow{Library: arrivalLibrary, Path: "A/a.mkv", Language: "en", Text: "A/a.en.srt", Source: dialogueFromSidecar, Modified: 1}
	french := dialogueRow{Library: arrivalLibrary, Path: "A/a.mkv", Language: "fr", Text: "A/a.fr.srt", Source: dialogueFromSidecar, Modified: 1}
	other := dialogueRow{Library: arrivalLibrary, Path: "B/b.mkv", Language: "fr", Text: "B/b.fr.srt", Source: dialogueFromSidecar, Modified: 1}
	if _, err := catalog.ReplaceDialogue(t.Context(), files, []dialogueRow{english, french, other}); err != nil {
		t.Fatal(err)
	}
	english.Modified = 2

	if _, err := catalog.ReplaceDialogue(t.Context(), files, []dialogueRow{english}); err != nil {
		t.Fatal(err)
	}

	if got, want := dialogueRowsOf(t, agent), []dialogueRow{english, other}; !slices.Equal(got, want) {
		t.Errorf("rows = %+v, want %+v", got, want)
	}
}
