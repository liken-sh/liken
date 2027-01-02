package main

// answers.go has the answers of each provider, in the form of its own API.
// The files that the component's tests keep from real answers are used as they
// are where one fits: the videos of TMDb, the file lists of PeerTube and of
// the Internet Archive, and the first rows of each IMDb dataset.

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type object = map[string]any

func (p *providers) film(id string) (film, bool) {
	if held := p.films[id]; len(held) > 0 {
		return p.world.Films[held[0]], true
	}
	return film{}, false
}

func (p *providers) show(id string) (series, bool) {
	if held := p.shows[id]; len(held) > 0 {
		return p.world.Series[held[0]], true
	}
	return series{}, false
}

func tmdbMissing() answer {
	return refused(404, `{"success":false,"status_code":34,"status_message":"The resource you requested could not be found."}`)
}

func (p *providers) tmdb(path string, query url.Values) answer {
	parts := strings.Split(strings.Trim(path, "/"), "/")[1:]
	rest := strings.Join(parts[min(2, len(parts)):], "/")
	switch parts[0] {
	case "configuration":
		return said(object{"images": object{"secure_base_url": "https://image.tmdb.org/t/p/", "poster_sizes": []string{"w92", "w342", "w780", "original"},
			"backdrop_sizes": []string{"w300", "w1280", "original"}, "logo_sizes": []string{"w300", "w500", "original"}, "still_sizes": []string{"w300", "original"}}})
	case "search":
		return p.tmdbSearch(parts[1], query)
	case "find":
		return p.tmdbFind(parts[1])
	case "person":
		return p.tmdbPerson(parts[1], rest)
	case "movie":
		if f, held := p.film(parts[1]); held {
			return p.tmdbFilm(f, rest)
		}
	case "tv":
		if s, held := p.show(parts[1]); held {
			return p.tmdbShow(s, rest)
		}
	}
	return tmdbMissing()
}

func filmResult(f film) object {
	return object{"id": f.TMDb, "title": f.Title, "original_title": f.Original, "release_date": fmt.Sprintf("%d-03-04", f.Year), "origin_country": []string{"US"}}
}

func showResult(s series) object {
	return object{"id": s.TMDb, "name": s.Title, "original_name": s.Title, "first_air_date": fmt.Sprintf("%d-01-20", s.Year), "origin_country": []string{"GB"}}
}

// A search answers every title of that name, one of the same name from
// another year, and for some names nothing.
func (p *providers) tmdbSearch(kind string, query url.Values) answer {
	name := query.Get("query")
	results := []object{}
	if kind == "movie" {
		for _, n := range p.films[titleKey(name)] {
			results = append(results, filmResult(p.world.Films[n]))
		}
	} else {
		for _, n := range p.shows[titleKey(name)] {
			results = append(results, showResult(p.world.Series[n]))
		}
	}
	if len(results) > 0 && number(name, 3) == 1 {
		other := object{"id": 88000 + number(name, 1000), "title": name, "name": name, "release_date": "1931-01-01", "first_air_date": "1931-01-01"}
		results = append([]object{other}, results...)
	}
	return said(object{"page": 1, "results": results, "total_results": len(results)})
}

func (p *providers) tmdbFind(id string) answer {
	found := object{"movie_results": []object{}, "tv_results": []object{}, "person_results": []object{}}
	if f, held := p.film(id); held {
		found["movie_results"] = []object{filmResult(f)}
	}
	if s, held := p.show(id); held {
		found["tv_results"] = []object{showResult(s)}
	}
	for _, one := range p.world.People {
		if one.IMDb != "" && one.IMDb == id {
			found["person_results"] = []object{{"id": one.TMDb, "name": one.Name}}
		}
	}
	return said(found)
}

func (p *providers) tmdbPerson(id, rest string) answer {
	n, err := strconv.Atoi(id)
	if n -= 5000; err != nil || n < 0 || n >= len(p.world.People) || n%41 == 40 {
		return tmdbMissing()
	}
	one := p.world.People[n]
	if rest == "external_ids" {
		return said(object{"id": one.TMDb, "imdb_id": one.IMDb, "wikidata_id": fmt.Sprintf("Q%d", 100+n), "tvrage_id": 0})
	}
	held := object{"id": one.TMDb, "name": one.Name, "biography": one.Biography, "birthday": nil, "deathday": nil, "profile_path": nil}
	if one.Born != "" {
		held["birthday"] = one.Born
	}
	if one.Died != "" {
		held["deathday"] = one.Died
	}
	if one.Headshot {
		held["profile_path"] = fmt.Sprintf("/person%d.jpg", n)
	}
	return said(held)
}

func (p *providers) tmdbCredits(cast []int, aggregate bool) answer {
	actors, crew := []object{}, []object{}
	for at, place := range cast {
		one := p.world.People[place]
		actor := object{"id": one.TMDb, "name": one.Name, "order": (at * 3) % len(cast), "profile_path": nil}
		if one.Headshot {
			actor["profile_path"] = fmt.Sprintf("/person%d.jpg", place)
		}
		if aggregate {
			actor["roles"] = []object{{"character": fmt.Sprintf("Part %d", at)}}
		} else {
			actor["character"] = fmt.Sprintf("Part %d / \"Nick\"", at)
		}
		actors = append(actors, actor)
	}
	for at, job := range []string{"Director", "Screenplay", "Director of Photography", "Original Music Composer"} {
		one := p.world.People[cast[at%len(cast)]]
		member := object{"id": one.TMDb, "name": one.Name, "department": []string{"Directing", "Writing", "Camera", "Sound"}[at]}
		if aggregate {
			member["jobs"] = []object{{"job": job}}
		} else {
			member["job"] = job
		}
		crew = append(crew, member)
	}
	return said(object{"cast": actors, "crew": crew})
}

func tmdbImages(name string, lists ...string) answer {
	held := object{}
	for _, list := range lists {
		images := []object{}
		for at := range number(name+list, 4) {
			image := object{"file_path": fmt.Sprintf("/%s-%s-%d.jpg", name, list, at), "vote_average": float64(at*7%10) + 0.25, "vote_count": at, "iso_639_1": nil}
			if at%3 != 2 {
				image["iso_639_1"] = []string{"en", "fr"}[at%2]
			}
			images = append(images, image)
		}
		held[list] = images
	}
	return said(held)
}

func (p *providers) tmdbFilm(f film, rest string) answer {
	id := fmt.Sprint(f.TMDb)
	switch rest {
	case "":
		held := object{"id": f.TMDb, "overview": "Somebody finds a letter & a <map>.\nThen it rains.", "tagline": "", "genres": []object{{"name": "Drama"}, {"name": "Science Fiction"}},
			"production_companies": []object{{"name": "Harbor Light Pictures"}}, "release_date": fmt.Sprintf("%d-03-04", f.Year), "runtime": f.Minutes,
			"vote_average": float64(number(id, 100)) / 10, "vote_count": number(id, 5000)}
		if f.N%3 == 0 {
			held["tagline"] = "Nobody  leaves\n the harbor."
		}
		if f.N%11 == 4 {
			held["overview"] = ""
		}
		return said(held)
	case "external_ids":
		return said(object{"id": f.TMDb, "imdb_id": f.IMDb, "wikidata_id": nil})
	case "release_dates":
		return said(object{"id": f.TMDb, "results": []object{{"iso_3166_1": "DE", "release_dates": []object{{"certification": "12"}}},
			{"iso_3166_1": "US", "release_dates": []object{{"certification": ""}, {"certification": []string{"PG", "R", "NR", ""}[f.N%4]}}}}})
	case "credits":
		return p.tmdbCredits(f.Cast, false)
	case "images":
		return tmdbImages("film"+id, "posters", "backdrops", "logos")
	case "videos":
		if f.N%3 == 0 {
			return answer{status: 200, body: p.recorded("tmdb-videos-movie.json"), headers: map[string]string{"Content-Type": "application/json"}}
		}
		return said(object{"id": f.TMDb, "results": []object{}})
	case "keywords":
		return said(object{"id": f.TMDb, "keywords": []object{{"id": 1, "name": []string{"heist", "bank robbery", "detective", "sea"}[f.N%4]}, {"id": 2, "name": "Café Society"}}})
	case "alternative_titles":
		return said(object{"id": f.TMDb, "titles": []object{{"iso_3166_1": "FR", "title": "Le " + f.Title}}})
	}
	return tmdbMissing()
}

var tmdbSeasonPath = regexp.MustCompile(`^season/(\d+)(?:/episode/(\d+))?(/images)?$`)

func (p *providers) tmdbShow(s series, rest string) answer {
	id := fmt.Sprint(s.TMDb)
	switch rest {
	case "":
		return said(object{"id": s.TMDb, "overview": "A town & its ferry.", "tagline": "All aboard.", "genres": []object{{"name": "Drama"}, {"name": "Sci-Fi & Fantasy"}},
			"networks": []object{{"name": "Northwind Television"}}, "created_by": []object{{"name": p.world.People[s.Cast[0]].Name}},
			"first_air_date": fmt.Sprintf("%d-01-20", s.Year), "episode_run_time": []int{45}, "vote_average": 8, "vote_count": 12})
	case "external_ids":
		return said(object{"id": s.TMDb, "imdb_id": s.IMDb, "tvdb_id": s.TVDb})
	case "content_ratings":
		return said(object{"results": []object{{"iso_3166_1": "US", "rating": "TV-14"}}})
	case "aggregate_credits", "credits":
		return p.tmdbCredits(s.Cast, rest == "aggregate_credits")
	case "images":
		return tmdbImages("show"+id, "posters", "backdrops", "logos")
	case "videos":
		return said(object{"results": []object{{"iso_639_1": "en", "name": "Clip", "key": "clip" + id, "site": "Vimeo", "size": 720, "type": "Clip", "published_at": "2001-02-03T00:00:00.000Z"}}})
	case "keywords":
		return said(object{"id": s.TMDb, "results": []object{{"id": 3, "name": "small town"}}})
	}
	match := tmdbSeasonPath.FindStringSubmatch(rest)
	if match == nil {
		return tmdbMissing()
	}
	season, _ := strconv.Atoi(match[1])
	episodes := []object{}
	for _, e := range s.Episodes {
		if e.Season == season {
			episodes = append(episodes, object{"episode_number": e.Number, "name": e.Title, "air_date": e.Aired, "season_number": season})
		}
	}
	switch {
	case len(episodes) == 0:
		return tmdbMissing()
	case match[2] != "":
		return tmdbImages("still"+id+"-"+match[1]+"-"+match[2], "stills")
	case match[3] != "":
		return tmdbImages("season"+id+"-"+match[1], "posters")
	}
	return said(object{"episodes": episodes, "season_number": season})
}

func (p *providers) omdb(query url.Values) answer {
	id := query.Get("i")
	f, isFilm := p.film(id)
	s, isShow := p.show(id)
	if (!isFilm && !isShow) || number(id, 13) == 4 {
		return said(object{"Response": "False", "Error": "Incorrect IMDb ID."})
	}
	title, year := f.Title, f.Year
	if isShow {
		title, year = s.Title, s.Year
	}
	score := number(id, 90) + 10
	held := object{"Title": title, "Year": fmt.Sprint(year), "Rated": []string{"PG-13", "N/A", "TV-MA"}[number(id, 3)], "Plot": "A plot & more.", "imdbID": id, "Metascore": "N/A",
		"imdbRating": fmt.Sprintf("%.1f", float64(score)/10), "imdbVotes": "12,345", "Response": "True", "Runtime": "90 min", "Genre": "Drama, Crime",
		"Ratings": []object{{"Source": "Internet Movie Database", "Value": fmt.Sprintf("%.1f/10", float64(score)/10)}}}
	if score%2 == 0 {
		held["Ratings"] = append(held["Ratings"].([]object), object{"Source": "Rotten Tomatoes", "Value": fmt.Sprintf("%d%%", score)}, object{"Source": "Metacritic", "Value": fmt.Sprintf("%d/100", score)})
		held["Metascore"] = fmt.Sprint(score)
	}
	return said(held)
}

func (p *providers) fanart(path string) answer {
	id := path[strings.LastIndexByte(path, '/')+1:]
	_, isFilm := p.film(id)
	s, isShow := p.show(id)
	images := func(name string, seasons ...int) []object {
		held := []object{}
		for at := range number(id+name, 4) {
			one := object{"id": fmt.Sprint(at), "url": fmt.Sprintf("https://assets.fanart.tv/fanart/%s-%s-%d.png", id, name, at), "lang": []string{"en", "00", "de"}[at%3], "likes": fmt.Sprint(at * 3 % 7)}
			if len(seasons) > 0 {
				one["season"] = fmt.Sprint(seasons[at%len(seasons)])
				if at == 2 {
					one["season"] = "all"
				}
			}
			held = append(held, one)
		}
		return held
	}
	switch {
	case strings.HasPrefix(path, "/v3/movies/") && isFilm && number(id, 9) != 3:
		held := object{"name": "a film", "tmdb_id": id}
		for _, name := range []string{"movieposter", "moviebackground", "hdmovielogo", "movielogo", "hdmovieclearart", "movieart", "moviebanner", "moviethumb", "moviedisc"} {
			held[name] = images(name)
		}
		return said(held)
	case strings.HasPrefix(path, "/v3/tv/") && isShow && s.N%5 != 4:
		held := object{"name": "a show", "thetvdb_id": id}
		for _, name := range []string{"tvposter", "showbackground", "hdtvlogo", "clearlogo", "hdclearart", "clearart", "tvbanner", "tvthumb"} {
			held[name] = images(name)
		}
		held["seasonposter"], held["seasonbanner"] = images("seasonposter", 1, 2, 3), images("seasonbanner", 1, 2)
		return said(held)
	}
	return refused(404, `{"status":"error","error message":"Not found"}`)
}

func (p *providers) tvmaze(path string, query url.Values) answer {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id := "maze" + parts[min(1, len(parts)-1)]
	if parts[0] == "lookup" {
		id = query.Get("imdb") + query.Get("thetvdb")
	}
	s, held := p.show(id)
	if !held || s.N%7 == 6 {
		return refused(404, "null")
	}
	image := func(name string) object {
		return object{"medium": "https://static.tvmaze.com/m/" + name + ".jpg", "original": "https://static.tvmaze.com/o/" + name + ".jpg"}
	}
	rest := strings.Join(parts[min(2, len(parts)):], "/")
	if parts[0] == "lookup" {
		rest = ""
	}
	switch rest {
	case "":
		show := object{"id": s.TVmaze, "name": s.Title, "premiered": fmt.Sprintf("%d-01-20", s.Year), "genres": []string{"Drama", "Mystery"}, "runtime": nil, "averageRuntime": 47,
			"summary": "<p><b>A town</b> &amp; its ferry.</p>", "rating": object{"average": 7.5}, "network": object{"id": 1, "name": "Northwind"}, "webChannel": nil,
			"image": image(fmt.Sprint(s.TVmaze)), "externals": object{"imdb": s.IMDb, "thetvdb": s.TVDb, "tvrage": nil}}
		if s.N%4 == 2 {
			show["image"], show["summary"], show["network"] = nil, nil, nil
		}
		return said(show)
	case "cast":
		cast := []object{}
		for at, place := range s.Cast {
			one := p.world.People[place]
			cast = append(cast, object{"person": object{"id": 60000 + place, "name": one.Name, "image": image("p" + fmt.Sprint(place))}, "character": object{"id": at, "name": fmt.Sprintf("Part %d", at)}})
		}
		return said(cast)
	case "crew":
		return said([]object{{"type": "Creator", "person": object{"id": 60000 + s.Cast[0], "name": p.world.People[s.Cast[0]].Name}}})
	case "images":
		images := []object{}
		for at, kind := range []string{"poster", "background", "banner", "poster"} {
			images = append(images, object{"id": at, "type": kind, "main": at == 3, "resolutions": object{"original": object{"url": fmt.Sprintf("https://static.tvmaze.com/i/%d-%d.jpg", s.TVmaze, at), "width": 680, "height": 1000}}})
		}
		return said(images)
	}
	return refused(404, "null")
}

// The name in a search is the title, sometimes with its year and a word.
func (p *providers) searched(text string) (film, bool) {
	words := strings.Fields(text)
	for end := len(words); end > 0; end-- {
		if f, held := p.film(titleKey(strings.Join(words[:end], " "))); held {
			return f, true
		}
	}
	return film{}, false
}

func (p *providers) peertube(path string, query url.Values) answer {
	if uuid, held := strings.CutPrefix(path, "/api/v1/videos/"); held {
		name := "peertube-video-files.json"
		if number(uuid, 2) == 1 {
			name = "peertube-video-hls.json"
		}
		// The recorded answers name hosts that no hosts file has.
		body := regexp.MustCompile(`https://[^/"]+/`).ReplaceAll(p.recorded(name), []byte("https://peertube.example/"))
		return answer{status: 200, body: body, headers: map[string]string{"Content-Type": "application/json"}}
	}
	if path != "/api/v1/search/videos" {
		return p.trailer(path)
	}
	f, held := p.searched(query.Get("search"))
	if !held || f.N%3 == 1 {
		return said(object{"total": 0, "data": []object{}})
	}
	data := []object{}
	for at, kind := range []string{"Official Trailer [4K Ultra HD]", "Teaser Trailer", "Interview"} {
		data = append(data, object{"uuid": fmt.Sprintf("6e1c2d78-2f3a-4b21-9f9a-%012d", f.N*10+at), "shortUUID": fmt.Sprintf("short%d-%d", f.N, at),
			"name": fmt.Sprintf("%s (%d) - %s", strings.ToUpper(f.Title), f.Year, kind), "duration": 144 + at, "publishedAt": "2026-07-14T05:31:30.825Z",
			"url": "https://peertube.example/w/x", "language": object{"id": "en", "label": "English"}})
	}
	return said(object{"total": len(data), "data": data})
}

func (p *providers) archive(path string, query url.Values) answer {
	switch {
	case path == "/advancedsearch.php":
		name := query.Get("q")
		if at := strings.Index(name, `title:("`); at >= 0 {
			name = strings.ReplaceAll(strings.TrimSuffix(name[at+len(`title:("`):], `")`), `\"`, `"`)
		}
		f, held := p.searched(name)
		if !held || f.N%4 == 2 {
			return said(object{"response": object{"numFound": 0, "docs": []object{}}})
		}
		return said(object{"response": object{"numFound": 3, "docs": []object{
			{"identifier": fmt.Sprintf("trailer_item_%d", f.N), "title": f.Title, "year": fmt.Sprint(f.Year), "mediatype": "movies"},
			{"identifier": fmt.Sprintf("other_%d", f.N), "title": []string{f.Title + " trailer"}, "year": f.Year, "date": fmt.Sprintf("%d-01-11T00:00:00Z", f.Year), "licenseurl": "http://creativecommons.org/licenses/publicdomain/", "mediatype": "movies"},
			{"identifier": "another", "title": f.Title + " theatrical trailer (1901)", "mediatype": "movies"}}}})
	case strings.HasPrefix(path, "/metadata/"):
		name := "archive-item-trailer.json"
		if number(path, 3) == 1 {
			name = "archive-item-film.json"
		}
		return answer{status: 200, body: p.recorded(name), headers: map[string]string{"Content-Type": "application/json"}}
	}
	return p.trailer(path)
}

// trailer is the file of a trailer.
func (p *providers) trailer(path string) answer {
	if number(path, 7) == 3 {
		return refused(404, "gone")
	}
	return answer{status: 200, body: videoFile(seeded(path), 2, 0), headers: map[string]string{"Content-Type": "video/mp4"}}
}

func (p *providers) theintrodb(query url.Values) answer {
	key := sortedQuery(query)
	if number(key, 3) == 0 {
		return refused(404, `{"error":"not found"}`)
	}
	return said(object{"intro": []object{{"start_ms": 1000 * number(key, 60), "end_ms": 90000}}, "recap": []object{}, "credits": []object{{"start_ms": 1200000, "end_ms": nil}},
		"preview": []object{{"start_ms": nil, "end_ms": 5000}}})
}

func (p *providers) introdb(query url.Values) answer {
	key := sortedQuery(query)
	if number(key, 3) == 1 {
		return refused(404, `{"error":"not found"}`)
	}
	return said(object{"intro": object{"start_ms": 2000, "end_ms": 62000}, "recap": nil, "outro": object{"start_ms": 1300000 + number(key, 1000), "end_ms": 1400000}})
}

// dataset is one IMDb file: the rows that the tests keep, and then the rows of
// this library.
func (p *providers) dataset(name, known string) answer {
	const tag = `"comparison-1"`
	headers := map[string]string{"ETag": tag, "Last-Modified": "Tue, 01 Jan 2030 05:00:00 GMT", "Content-Type": "binary/octet-stream"}
	if known == tag {
		return answer{status: 304, headers: headers}
	}
	held, err := os.Open(filepath.Join(p.testdata, "imdb", name))
	if err != nil {
		panic(err) // The files are in the repository.
	}
	defer held.Close()
	packed, err := gzip.NewReader(held)
	if err != nil {
		panic(err)
	}
	rows, _ := io.ReadAll(packed)
	var out bytes.Buffer
	to := gzip.NewWriter(&out)
	_, _ = to.Write(rows)
	w := p.world
	title := func(id, name string, cast []int) {
		switch {
		case number(id, 8) == 2:
		case strings.Contains(string(rows[:40]), "averageRating"):
			fmt.Fprintf(to, "%s\t%.1f\t%d\n", id, float64(number(id, 90)+10)/10, number(id, 100000))
		case strings.Contains(string(rows[:40]), "nconst\tprimaryName"):
		case strings.HasPrefix(string(rows), "titleId"):
			fmt.Fprintf(to, "%s\t1\t%s\tUS\t\\N\timdbDisplay\t\\N\t0\n%s\t2\tLa \"%s\"\tFR\tfr\t\\N\t\\N\t0\n%s\t3\t%s\t\\N\t\\N\toriginal\t\\N\t1\n", id, name, id, name, id, name)
		case strings.Contains(string(rows[:40]), "ordering\tnconst"):
			for at, place := range cast {
				if one := w.People[place]; one.IMDb != "" {
					fmt.Fprintf(to, "%s\t%d\t%s\t%s\t\\N\t[\"Part \\\"%d\\\"\"]\n", id, at+1, one.IMDb, []string{"actor", "actress", "director", "writer", "editor"}[at%5], at)
				}
			}
		}
	}
	for _, f := range w.Films {
		title(f.IMDb, f.Title, f.Cast)
	}
	for _, s := range w.Series {
		title(s.IMDb, s.Title, s.Cast)
		for _, e := range s.Episodes {
			if strings.Contains(string(rows[:60]), "parentTconst") {
				fmt.Fprintf(to, "%s\t%s\t%d\t%d\n", e.IMDb, s.IMDb, e.Season, e.Number)
			} else if strings.Contains(string(rows[:40]), "averageRating") {
				title(e.IMDb, e.Title, nil)
			}
		}
	}
	if strings.Contains(string(rows[:40]), "nconst\tprimaryName") {
		for _, one := range w.People {
			if one.IMDb != "" {
				fmt.Fprintf(to, "%s\t%s\t1970\t\\N\tactor\t\\N\n", one.IMDb, one.Name)
			}
		}
	}
	_ = to.Close()
	return answer{status: 200, body: out.Bytes(), headers: headers}
}

var wikidataClass = regexp.MustCompile(`wd:(Q\d+)`)

func (p *providers) wikidata(query string) answer {
	type value struct {
		Value string `json:"value"`
	}
	rows := []map[string]value{}
	if strings.Contains(query, "P570") {
		for n, one := range p.world.People {
			if one.Died == "2029-12-20" {
				row := map[string]value{"person": {fmt.Sprintf("http://www.wikidata.org/entity/Q%d", 100+n)}, "died": {one.Died + "T00:00:00Z"}}
				if n%2 == 0 && one.IMDb != "" {
					row["imdb"] = value{one.IMDb}
				} else {
					row["tmdb"] = value{fmt.Sprint(one.TMDb)}
				}
				rows = append(rows, row)
			}
		}
	} else {
		for at, match := range wikidataClass.FindAllStringSubmatch(query, -1) {
			ids := []string{}
			for _, f := range p.world.Films {
				if f.N%22 == at || f.N%9 == at {
					ids = append(ids, f.IMDb)
				}
			}
			rows = append(rows, map[string]value{"class": {"http://www.wikidata.org/entity/" + match[1]}, "ids": {strings.Join(ids, " ")}})
		}
	}
	data, _ := json.Marshal(object{"results": object{"bindings": rows}})
	return answer{status: 200, body: data, headers: map[string]string{"Content-Type": "application/sparql-results+json"}}
}
