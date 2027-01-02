package main

// nfo.go writes the .nfo files: whole ones, the files that other programs
// write, and broken ones.

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

func escaped(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

func (w *world) filmNFO(f *film) string {
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, "  "+format+"\n", args...) }
	out.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\" standalone=\"yes\"?>\n<movie>\n")
	line("<title>%s</title>", escaped(f.Title))
	line("<originaltitle>%s</originaltitle>", escaped(f.Original))
	line("<year>%d</year>", f.Year)
	if f.N%4 != 1 {
		line("<premiered>%d-03-%02d</premiered>", f.Year, 1+f.N%28)
	}
	if f.N%3 != 0 {
		line("<plot>Somebody finds a %s &amp; keeps it.</plot>", strings.ToLower(nameNouns[f.N%len(nameNouns)]))
		line("<genre>Drama</genre>")
		line("<genre>%s</genre>", []string{"Science Fiction", "Sci-Fi", "comedy", "Action / Crime", "Film-Noir"}[f.N%5])
	}
	if f.N%5 == 2 {
		line("<tagline>Look again.</tagline>")
		line("<mpaa>Rated PG-13</mpaa>")
		line("<set><name>%s Collection</name><overview>All of them.</overview></set>", nameNouns[f.N/10%len(nameNouns)])
		line("<tag>heist film</tag>")
	}
	if f.N%5 == 3 {
		line("<set>%s Collection</set>", nameNouns[f.N/10%len(nameNouns)])
		line("<ratings><rating name=\"imdb\" max=\"10\" default=\"true\"><value>7.0</value><votes>1234</votes></rating></ratings>")
		line("<runtime>%d min</runtime>", f.Minutes)
	}
	if f.N%4 == 2 {
		for at, place := range f.Cast {
			one := w.People[place]
			line("<actor>\n    <name>%s</name>\n    <role>Role %d</role>\n    <order>%d</order>\n    <tmdbid>%d</tmdbid>\n  </actor>", escaped(one.Name), at, at, one.TMDb)
		}
		line("<director tmdbid=\"%d\">%s</director>", w.People[f.Cast[0]].TMDb, escaped(w.People[f.Cast[0]].Name))
		line("<credits>%s</credits>", escaped(w.People[f.Cast[1]].Name))
	}
	if f.N%6 != 4 {
		line("<uniqueid type=\"tmdb\" default=\"true\">%d</uniqueid>", f.TMDb)
		if f.N%2 == 0 {
			line("<uniqueid type=\"imdb\">%s</uniqueid>", f.IMDb)
		}
	}
	if f.N%7 == 5 {
		line("<fileinfo>\n    <streamdetails>\n      <video><codec>h264</codec><width>1920</width><height>1080</height><durationinseconds>%d</durationinseconds></video>\n      <audio><codec>dts</codec></audio>\n    </streamdetails>\n  </fileinfo>", f.Minutes*60)
	}
	line("<lockdata>false</lockdata>")
	out.WriteString("</movie>")
	return out.String()
}

func (w *world) writeFilmNFO(v *volume, f *film, name string) {
	path := f.Path + "/movie.nfo"
	text := w.filmNFO(f)
	switch f.N % 16 {
	case 0, 1, 2, 3, 4:
		v.text(path, text+"\n")
	case 5:
		v.text(f.Path+"/"+name+".nfo", text)
	case 6, 7, 8:
		// None, so identity has to find the title by its name.
	case 9:
		w.writeBrokenNFO(v, path, text, f.N/16)
	case 10:
		v.text(path, "\ufeff"+strings.ReplaceAll(text, "\n", "\r\n"))
	case 11:
		v.text(path, strings.Replace(text, "<movie>", "<!-- by hand --><movie xmlns:x=\"urn:x\" x:y='1'>\n  <!-- <title>no</title> --><x:title>other</x:title>", 1))
	case 12:
		v.text(path, strings.Replace(text, "<title>", "<plot><![CDATA[A <b>bold</b> & plain\u2028plot]]></plot>\n\t<title>", 1))
	case 13:
		v.text(path, text+"\nhttps://www.themoviedb.org/movie/"+fmt.Sprint(f.TMDb)+"\n")
	case 14:
		v.text(path, "<movie>\n<title>"+escaped(f.Title)+"</title>\n<imdbid>"+f.IMDb+"</imdbid><tmdbid>"+fmt.Sprint(f.TMDb)+"</tmdbid></movie>")
	case 15:
		v.text(path, "https://www.imdb.com/title/"+f.IMDb+"/\n")
	}
}

// writeBrokenNFO writes each form of a file that a reader can refuse, or can
// read on where it must not.
func (w *world) writeBrokenNFO(v *volume, path, text string, form int) {
	switch form % brokenForms {
	case 0:
		v.text(path, "")
	case 1:
		v.text(path, text[:len(text)*2/3])
	case 2:
		v.text(path, strings.Replace(text, "</movie>", "</film>", 1))
	case 3:
		v.text(path, strings.Replace(text, "utf-8", "ISO-8859-1", 1))
	case 4:
		v.text(path, "<?xml version=\"1.0\"?>\n")
	case 5:
		v.text(path, strings.Replace(text, "&amp;", "& ", 1))
	case 6:
		v.text(path, strings.Replace(text, "<year>", "<plot>A&nbsp;plot&eacute; &#233; &#xe9; &bogus;</plot><year>", 1))
	case 7:
		words := utf16.Encode([]rune(strings.Replace(text, "utf-8", "utf-16", 1)))
		data := []byte{0xff, 0xfe}
		for _, word := range words {
			data = binary.LittleEndian.AppendUint16(data, word)
		}
		v.write(path, data)
	case 8:
		v.text(path, strings.ReplaceAll(text, "movie>", "video>"))
	case 9:
		v.write(path, []byte(strings.Replace(text, "<year>", "<plot>caf\xe9</plot><year>", 1)))
	case 10:
		v.text(path, text+"\n"+text)
	case 11:
		v.text(path, strings.Replace(text, "<year>", "<year>about ", 1))
	case 12:
		v.text(path, strings.Replace(text, "<title>", "<br><title>", 1))
	}
}

// The forms of a broken file that writeBrokenNFO has.
const brokenForms = 13

func (w *world) seriesNFO(s *series) string {
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, "  "+format+"\n", args...) }
	out.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<tvshow>\n")
	line("<title>%s</title>", escaped(s.Title))
	line("<year>%d</year>", s.Year)
	if s.N%3 != 2 {
		line("<premiered>%d-01-20</premiered>", s.Year)
		line("<plot>A town by the sea &amp; its ferry.</plot>")
		line("<genre>Drama</genre>")
		line("<studio>Northwind Television</studio>")
		line("<mpaa>TV-MA</mpaa>")
	}
	if s.N%4 == 1 {
		line("<actor><name>%s</name><role>Ember</role></actor>", escaped(w.People[s.Cast[0]].Name))
		line("<creator>%s</creator>", escaped(w.People[s.Cast[1]].Name))
	}
	line("<uniqueid type=\"tvdb\" default=\"true\">%d</uniqueid>", s.TVDb)
	if s.N%2 == 0 {
		line("<uniqueid type=\"tmdb\">%d</uniqueid>", s.TMDb)
		line("<uniqueid type=\"imdb\">%s</uniqueid>", s.IMDb)
	}
	out.WriteString("</tvshow>\n")
	return out.String()
}

func episodeNFO(e episode, n int) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<episodedetails>
  <title>%s</title>
  <season>%d</season>
  <episode>%d</episode>
  <aired>%s</aired>
  <plot>Number %d of them.</plot>
  <director>Lena Sorel</director>
  <uniqueid type="tvdb">%d</uniqueid>
</episodedetails>
`, escaped(e.Title), e.Season, e.Number, e.Aired, n, 2000000+n)
}
