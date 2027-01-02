package main

// films.go writes the folders of the films. Each property of a folder turns
// with the number of the film at a period of its own, so a library of a few
// dozen films already has most pairs of them.

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

func filmFolder(f *film) string {
	title := plain(f.Title)
	release := strings.Join(strings.Fields(title), ".")
	switch f.N % 9 {
	case 1:
		return fmt.Sprintf("films/%s (%d) [tmdbid-%d]", title, f.Year, f.TMDb)
	case 2:
		return fmt.Sprintf("films/%s.%d.1080p.BluRay.x264-GROUP", release, f.Year)
	case 3:
		return fmt.Sprintf("films/Action & Adventure/%s [%d]", title, f.Year)
	case 4:
		return fmt.Sprintf("films/%s (%d) [imdbid-%s]", title, f.Year, f.IMDb)
	case 5:
		return "films/" + title
	case 6:
		return fmt.Sprintf("films/Sets/%s Collection/%s (%d)", pick(rand.New(rand.NewPCG(uint64(f.N/18), 3)), nameNouns), title, f.Year)
	}
	return fmt.Sprintf("films/%s (%d)", title, f.Year)
}

func (w *world) writeFilm(v *volume, f *film) {
	rng := v.rng
	f.Path = filmFolder(f)
	name := f.Path[strings.LastIndexByte(f.Path, '/')+1:]
	stem := f.Path + "/" + name
	extension := []string{".mkv", ".mkv", ".mp4", ".mkv", ".avi", ".m4v"}[f.N%6]
	video := name + extension
	switch {
	case f.N%19 == 7: // in two parts
		video = name + " cd1" + extension
		v.write(stem+" cd2"+extension, videoFile(rng, f.Minutes/2, f.N))
		v.write(f.Path+"/"+video, videoFile(rng, f.Minutes/2, f.N))
	case f.N%23 == 11: // in two versions
		video = name + " - 1080p" + extension
		v.write(stem+" - 2160p"+extension, videoFile(rng, f.Minutes, 1))
		v.write(f.Path+"/"+video, videoFile(rng, f.Minutes, f.N))
	case f.N%29 == 13: // a download manager moves it
		v.write(stem+extension+".partial~", videoFile(rng, f.Minutes, f.N))
	case f.N%31 == 17: // no video at all, as when somebody deleted it
	case f.N%37 == 21: // a file that is no video
		v.text(stem+extension, "this is not a video\n")
	default:
		v.write(stem+extension, videoFile(rng, f.Minutes, f.N))
	}

	w.writeFilmNFO(v, f, name)
	w.writeArt(v, f.Path, name, f.N)
	w.writeLedgers(v, f.Path, video, f.N, true)

	if f.N%4 == 0 {
		v.text(stem+".en.srt", subRip(rng, f.Minutes, 25))
	}
	switch f.N % 13 {
	case 1:
		v.text(stem+".fr.forced.srt", subRip(rng, f.Minutes, 3))
		v.text(stem+".en.sdh.srt", subRip(rng, f.Minutes, 30))
	case 3:
		v.text(stem+".pt-BR.srt", "\ufeff"+subRip(rng, f.Minutes, 5))
		v.text(stem+".en.srt", "1\n00:00:01,000 --> 00:00:0\nbroken\n\n\n2\nno time\n")
	case 5:
		v.write(stem+".de.srt", []byte("1\n00:01:00,000 --> 00:01:02,000\nSch\xf6ne Stra\xdfe\n"))
		v.text(stem+".en.ass", "[Script Info]\n[Events]\nFormat: Layer, Start, End, Text\nDialogue: 0,0:00:01.00,0:00:02.00,Hello\\Nthere\n")
	case 7:
		v.text(stem+".en.vtt", "WEBVTT\n\n00:01.000 --> 00:02.000\nHello\n")
		v.text(stem+".en.srt", "")
	case 9:
		v.write(stem+".idx", []byte("# VobSub index file, v7\nid: en, index: 0\n"))
		v.write(stem+".sub", []byte{0, 0, 1, 0xba})
	}
	if f.N%6 == 2 {
		v.write(f.Path+"/Extras/Making Of.mkv", videoFile(rng, 12, 0))
		v.write(f.Path+"/Extras/"+name+"-trailer.mkv", videoFile(rng, 2, 0))
		v.write(f.Path+"/Behind The Scenes/Scene 1.mp4", videoFile(rng, 3, 5))
	}
	if f.N%10 == 4 {
		v.write(stem+"-trailer.mp4", videoFile(rng, 2, 5))
		v.write(f.Path+"/sample.mkv", videoFile(rng, 1, 0))
		v.write(f.Path+"/theme.mp3", []byte("ID3 theme"))
	}
	if f.N%11 == 6 {
		v.write(f.Path+"/Thumbs.db", []byte("thumbs"))
		v.write(f.Path+"/.DS_Store", []byte("store"))
		v.text(f.Path+"/readme.txt", "hello")
	}
}

// writeOddFolders writes what is beside the titles on a real share.
func (w *world) writeOddFolders(v *volume) {
	v.write("films/#recycle/Gone (1999)/Gone (1999).mkv", videoFile(v.rng, 90, 0))
	v.write("films/Downloads/Half (2001)/Half (2001).mkv", videoFile(v.rng, 90, 0))
	v.write("films/Loose Film (1988).mkv", videoFile(v.rng, 90, 2))
	v.text("films/notes.txt", "a file of a person")
	v.text("films/Empty Folder/.keep", "")
	// Each form of a broken .nfo file, which the small library has too few films
	// for.
	for form := range brokenForms {
		one := w.Films[2]
		one.Title, one.TMDb, one.IMDb = fmt.Sprintf("Torn Page %d", form), 600+form, fmt.Sprintf("tt%07d", 8800000+form)
		folder := fmt.Sprintf("films/%s (%d)", one.Title, one.Year)
		v.write(fmt.Sprintf("%s/%s (%d).mkv", folder, one.Title, one.Year), videoFile(v.rng, 90, 0))
		w.writeBrokenNFO(v, folder+"/movie.nfo", w.filmNFO(&one), form)
	}
	// Names with bytes that are not UTF-8, as an old share holds them.
	e := "\xe9"
	if !w.hasIntended() {
		e = "é"
	}
	v.write("films/Caf"+e+" Latin (1971)/Caf"+e+" Latin (1971).mkv", videoFile(v.rng, 80, 0))
	v.text("films/Caf"+e+" Latin (1971)/movie.nfo", "<movie><title>Café Latin</title><year>1971</year></movie>")
	v.write("films/Plain Folder (1972)/caf"+e+".mkv", videoFile(v.rng, 80, 0))
	v.write("films/Plain Folder (1972)/caf"+e+".fr.srt", []byte("1\n00:00:01,000 --> 00:00:02,000\n\xe9t\xe9\n"))
	// Two folders of one film, which share every id.
	for _, folder := range []string{"films/Twice (1990)", "films/Other/Twice (1990)"} {
		v.write(folder+"/Twice (1990).mkv", videoFile(v.rng, 100, 0))
		v.text(folder+"/movie.nfo", `<movie><title>Twice</title><year>1990</year><uniqueid type="tmdb">999</uniqueid></movie>`)
	}
	// A folder whose video is gone, with what the programs made for it.
	v.text("films/Vanished (1964)/movie.nfo", "<movie><title>Vanished</title><year>1964</year></movie>")
	v.write("films/Vanished (1964)/Vanished (1964).trickplay/320 - 10x10/0.jpg", picture(v.rng, 320, 180, false))
	v.text("films/Vanished (1964)/.liken/appearances/Vanished (1964).mkv.jsonl", "{}\n")
	v.text("films/Vanished (1964)/.liken/titles/Vanished (1964).mkv.jsonl", "{}\n")
	v.text("films/Vanished (1964)/.liken/probe.yaml", attemptLedger("Vanished (1964).mkv", "found"))
	v.write("films/Vanished (1964)/Other.mkv", videoFile(v.rng, 64, 0))
	// The model of the end titles, which titles-place reads.
	v.text("films/.liken/titles/model.json", `{"kind":"end"}`)
	v.text("films/.liken/identity.yaml", "attempts: []\n")
	v.text("shows/.liken/titles/model.json", `{"kind":"end"}`)
}

func (w *world) writeArt(v *volume, folder, name string, n int) {
	rng := v.rng
	small := func() []byte { return picture(rng, 40, 60, false) }
	if n%3 == 0 {
		v.write(folder+"/"+[]string{"folder.jpg", "poster.jpg", "cover.png"}[n/3%3], small())
	}
	if n%5 == 1 {
		v.write(folder+"/backdrop.jpg", small())
		v.write(folder+"/fanart1.jpg", small())
	}
	if n%7 == 2 {
		v.write(folder+"/logo.png", small())
		v.write(folder+"/"+name+"-banner.jpg", small())
	}
	if n%8 == 5 {
		v.write(folder+"/landscape.jpg", small())
		v.write(folder+"/disc.png", small())
		v.write(folder+"/clearart.png", nil)
	}
}
