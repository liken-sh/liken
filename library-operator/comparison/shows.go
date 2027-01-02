package main

// shows.go writes the folders of the series and their episodes.

import (
	"fmt"
	"strings"
)

func seriesFolder(s *series) string {
	title := plain(s.Title)
	switch s.N % 5 {
	case 1:
		return fmt.Sprintf("shows/%s (%d)", title, s.Year)
	case 3:
		return fmt.Sprintf("shows/%s (%d) [tvdbid-%d]", title, s.Year, s.TVDb)
	}
	return "shows/" + title
}

func (w *world) writeSeries(v *volume, s *series) {
	s.Path = seriesFolder(s)
	rng := v.rng
	switch s.N % 6 {
	case 0, 1, 2, 3:
		v.text(s.Path+"/tvshow.nfo", w.seriesNFO(s))
	case 4:
		v.text(s.Path+"/tvshow.nfo", "<tvshow><title>"+escaped(s.Title))
	}
	w.writeArt(v, s.Path, "show", s.N)
	w.writeLedgers(v, s.Path, "", s.N, false)
	title := plain(s.Title)
	seasons := map[int]bool{}
	for at := 0; at < len(s.Episodes); at++ {
		e := s.Episodes[at]
		n := s.N*1000 + at
		folder := fmt.Sprintf("%s/Season %02d", s.Path, e.Season)
		switch {
		case s.N%7 == 4:
			folder = s.Path
		case e.Season == 0:
			folder = s.Path + "/Specials"
		case s.N%7 == 5:
			folder = fmt.Sprintf("%s/Season %d", s.Path, e.Season)
		}
		code := fmt.Sprintf("S%02dE%02d", e.Season, e.Number)
		switch {
		case n%29 == 8 && at+1 < len(s.Episodes) && s.Episodes[at+1].Season == e.Season:
			code += fmt.Sprintf("-E%02d", e.Number+1) // two episodes in one file
			at++
		case n%11 == 3:
			code = fmt.Sprintf("%dx%02d", e.Season, e.Number)
		case n%37 == 20:
			code = "Episode with no number"
		}
		stem := folder + "/" + title + " - " + code
		if n%3 == 0 {
			stem += " - " + plain(e.Title)
		}
		name := stem[strings.LastIndexByte(stem, '/')+1:]
		v.write(stem+".mkv", videoFile(rng, 20+n%40, n))
		if n%4 == 0 {
			v.text(stem+".nfo", episodeNFO(e, n))
		}
		if n%9 == 1 {
			v.write(stem+"-thumb.jpg", picture(rng, 64, 36, false))
			v.text(stem+".en.srt", subRip(rng, 20, 10))
		}
		if n%5 == 2 {
			w.writeLedgers(v, folder, name+".mkv", n, false)
		}
		if !seasons[e.Season] {
			seasons[e.Season] = true
			if s.N%3 == 1 {
				v.write(fmt.Sprintf("%s/season%02d-poster.jpg", s.Path, e.Season), picture(rng, 40, 60, false))
				v.text(folder+"/season.nfo", fmt.Sprintf("<season><title>Season %d</title><seasonnumber>%d</seasonnumber><uniqueid type=\"tvdb\">%d</uniqueid></season>", e.Season, e.Season, 70+n))
			}
		}
	}
	if s.N%5 == 2 {
		v.write(s.Path+"/Extras/Bloopers.mkv", videoFile(rng, 4, 0))
		v.write(s.Path+"/Season 01/"+title+" - S01E77-thumb.jpg", picture(rng, 64, 36, false)) // its video is gone
	}
}
