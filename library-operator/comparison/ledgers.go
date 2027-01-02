package main

// ledgers.go writes the .liken directories that earlier runs left: a ledger of
// each fact, the records of the tools, and the files that a stopped writer
// left. Some are damaged or hold what no program writes now.

import (
	"fmt"
	"strings"
)

func attemptLedger(path, result string) string {
	return fmt.Sprintf("attempts:\n    - path: %q\n      at: 2026-09-02T14:00:00Z\n      result: %s\n", path, result)
}

const (
	fakeDetections = `{"format":"liken.sh/appearances/detections/v2","size":%d,"detector":{"name":"d","sha256":"aa"},"embedder":{"name":"e","sha256":"bb"}}
{"time":1.5,"keyframe":true,"faces":[{}]}
{"time":4000.25,"keyframe":false,"faces":[]}
`
	fakeReading = `{"time":1.0,"text":["THE END"]}` + "\n"
)

// writeLedgers writes one form of ledger for the title folder, or for the
// video where the caller names one.
func (w *world) writeLedgers(v *volume, folder, video string, n int, isFilm bool) {
	liken := folder + "/.liken/"
	put := func(name, text string) { v.text(liken+name, text) }
	switch n % 20 {
	case 1:
		put("identity.yaml", "items:\n    - path: .\n      candidates:\n        - id: {tmdb: 11}\n          title: Long Voyage\n          year: 1977\n          receipt: {title: match, year: match}\n"+attemptLedger(".", "candidates"))
	case 2:
		put("overview.yaml", "items:\n    - path: .\n      provider: tmdb\n      wrote: 3b1f\n      written: 2026-09-02T14:00:00Z\n"+attemptLedger(".", "found")+"      provider: [tmdb, omdb]\n")
		put("tagline.yaml", attemptLedger(".", "nothing"))
	case 3:
		if w.Size.Unreadable {
			put("identity.yaml", "items: [oh: {: no\n")
		}
	case 4:
		// The small library shows what a program does with a field that it doesn't
		// know. In a large one it would be one difference for each such film.
		text := attemptLedger(".", "error") + "      reason: \"yes\"\n"
		if w.Size.Name != "large" {
			text += "      aFieldOfALaterRelease: {deep: [1, 2]}\nanother: 7\n"
		}
		put("poster.yaml", text)
	case 5:
		put("identity.yaml", "items:\n    - path: .\n      id: {tmdb: \"7\", imdb: tt0000007}\n      reason: no\n      written: 2026-09-02T14:00:00.123456789Z\n"+attemptLedger(".", "found"))
	case 6:
		put("trailer.yaml", "trailers:\n    - path: .\n      provider: tmdb\n      key: abc_-9\n      site: youtube\n      url: https://www.youtube.com/watch?v=abc_-9\n      name: 'Trailer: \"one\"'\n      kind: trailer\n      language: en\n      official: true\n      published: \"2001-02-03\"\n      resolution: 1080\n      score: 90\n"+attemptLedger(".", "found"))
	case 7:
		put("marks.yaml", fmt.Sprintf("marks:\n    - path: %q\n      kind: credits\n      start: 1200000\n      source: theintrodb\n", video)+attemptLedger(video, "found"))
	case 8:
		put("identity.yaml", "")
		put("credits.yaml", "credits: []\n")
	}
	if !isFilm && video == "" {
		return
	}
	switch n % 12 {
	case 0:
		put("arrival.yaml", fmt.Sprintf("files:\n    - path: %q\n      at: 2021-05-04T03:02:01Z\n    - path: gone.mkv\n      at: 2020-01-01T00:00:00Z\n", video)+attemptLedger(video, "found"))
	case 1:
		put("appearances/"+video+".jsonl", fmt.Sprintf(fakeDetections, 4))
		put("appearances/"+video+".matches.json", "{}")
		put("appearances.yaml", fmt.Sprintf("appearances:\n    - path: %q\n      size: 4\n      embedder: {name: e, sha256: bb}\n      threshold: 0.363\n      margin: 0.05\n      gallery:\n        - {contributor: .contributors/bo/bo-reyes, name: Bo Reyes, headshot: missing}\n      named: {headshot: 4210, film: 1037}\n      people: 12\n      faceless: {start: 4000250, end: 4100000}\n", video)+attemptLedger(video, "found"))
	case 2:
		put("titles/"+video+".jsonl", fakeReading)
		put("titles.yaml", attemptLedger(video, "found"))
	case 3:
		put("trickplay.yaml", attemptLedger(video, "error")+"      reason: ffmpeg stopped\n      toneMapping: 1\n")
	case 4:
		put("dialogue.yaml", attemptLedger(video, "error")+"      reason: the read did not end\n")
	case 5:
		put("probe.yaml", fmt.Sprintf("probes:\n    - path: %q\n      at: 2026-09-02T14:00:00Z\n      modified: 1\n      size: 2\n      container: matroska\n      duration: 7200.5\n      bitrate: 1\n      streams:\n        - {kind: video, codec: h264, width: 1920, height: 1080}\n", video)+attemptLedger(video, "found"))
	case 6:
		put("identity.yaml.liken-tmp-old-job-probe", "half a fi")
		put("appearances/"+video+".jsonl.partial-node-1-77", "half")
		put("titles/"+video+".jsonl.partial-node-1-fresh-78", "half")
		v.text(folder+"/movie.nfo.liken-tmp-old-job", "<mov")
	}
	if n%4 != 3 || strings.Contains(video, "no number") {
		return
	}
	// The tiles of the video, which the color fact measures.
	base := video[:strings.LastIndexByte(video, '.')]
	tiles := folder + "/" + base + ".trickplay/320 - 2x2/"
	switch n % 24 {
	case 7:
		v.text(tiles+"0.jpg", "not a picture")
	case 11:
		v.text(folder+"/"+base+".trickplay/notes.txt", "no tiles")
	default:
		for sheet := range 1 + n%3 {
			v.write(fmt.Sprintf("%s%d.jpg", tiles, sheet), picture(v.rng, 640, 360, n%8 == 3))
		}
	}
	put("trickplay.yaml", attemptLedger(video, "found"))
}

// writeStore writes the people that earlier runs found: whole entries, one
// that a person edited, a merged one, and damaged ones.
func (w *world) writeStore(v *volume) {
	for n := 0; n < len(w.People); n += 7 {
		one := w.People[n]
		folder := fmt.Sprintf("films/.contributors/p%d/p%d-%d", n%10, n%10, n)
		ids := fmt.Sprintf("{tmdb: %d}", one.TMDb)
		switch n % 5 {
		case 0:
			v.text(folder+"/contributor.yaml", fmt.Sprintf("name: %q\nids: %s\nborn: %q\n", one.Name, ids, one.Born))
			v.text(folder+"/biography.txt", "An older text.\n")
			v.write(folder+"/headshot.jpg", picture(v.rng, 30, 40, false))
		case 1:
			v.text(folder+"/contributor.yaml", fmt.Sprintf("# by hand\nname: %q\nids: %s\nnickname: none\n", one.Name, ids))
		case 2:
			v.text(folder+"/biography.txt", "A text with no entry.\n")
		case 3:
			v.text(folder+"/contributor.yaml", fmt.Sprintf("name: %q\nmergedInto: .contributors/p0/p0-0\n", one.Name))
		case 4:
			v.text(folder+"/contributor.yaml", fmt.Sprintf("name: %q\nids: {imdb: %q}\ndied: \"2010-01-01\"\n", one.Name, one.IMDb))
			v.text(folder+"/.liken/contributor.ids.yaml", attemptLedger(".", "nothing"))
		}
	}
}

func (w *world) writeUnreadable(v *volume) {
	v.text("films/.contributors/zz/zz-top/contributor.yaml", "name: [broken\n")
	v.text("films/A Folder for a File (1981)/movie.nfo/a file in a folder", "")
	v.write("films/1/2/3/4/5/6/7/8/Deep Film (1980)/Deep Film (1980).mkv", videoFile(v.rng, 90, 0))
}

func (w *world) writeFranchises(v *volume) {
	member := func(n int) film { return w.Films[n%len(w.Films)] }
	v.text("franchises/Example Saga/franchise.yaml", fmt.Sprintf(`name: Example Saga
sources:
  - https://example.com/example-saga-timeline
calendar:
  unit: years
  zero: the Founding
  before: BF
  after: AF
universe: Prime
eras:
  - name: The First Age
    from: -5
    to: 5.5
art:
  poster: https://art.example/posters/saga.jpg
  fanart: https://art.example/missing.jpg
  logo: https://art.example/logos/saga.png
order:
  - movie: tmdb:%d
    released: 1999-06-18
    time: { from: -32, to: -32 }
  - series: tvdb:%d
    title: A Series
    seasons:
      - season: 1
      - season: 3
        episodes: [S03E01, S03E03-S03E05]
  - movie: imdb:%s
    universes: [Prime, Mirror-7]
    note: "yes"
`, member(0).TMDb, w.Series[0].TVDb, member(2).IMDb))
	v.text("franchises/İki Dünya/franchise.yaml", fmt.Sprintf("name: İki Dünya\norder:\n  - movie: tmdb:%d\n  - movie: tmdb:99999999\n    title: Not Here\n", member(1).TMDb))
	v.text("franchises/Other Art/franchise.yaml", "name: Other Art\nart: {backdrop: https://art.example/a.jpg}\norder:\n  - movie: tmdb:1\n")
	v.text("franchises/Broken/franchise.yaml", "name: Broken\norder: [\n")
	v.text("franchises/Unknown Field/franchise.yaml", "name: Unknown\ngalaxy: Prime\norder:\n  - movie: tmdb:1\n")
	v.text("franchises/No File/readme.md", "nothing")
	for n := range len(w.Films) / 100 {
		v.text(fmt.Sprintf("franchises/Saga %d/franchise.yaml", n), fmt.Sprintf("name: Saga %d\norder:\n  - movie: tmdb:%d\n  - movie: tmdb:%d\n", n, member(n*3).TMDb, member(n*3+1).TMDb))
	}
}
