package main

import (
	"cmp"
	"testing"
)

func TestAFilmInBlackAndWhite(t *testing.T) {
	gray := pictureEvidence{pictures: 600, colorless: 588}
	inColor := pictureEvidence{pictures: 600, colorless: 12}
	cases := []struct {
		name    string
		videos  []pictureEvidence
		genres  []string
		seconds int64
		want    string
	}{
		{name: "a gray film", videos: []pictureEvidence{gray}, genres: []string{"Drama"}, want: "98% of the pictures have no color"},
		{name: "a color film", videos: []pictureEvidence{inColor}},
		{name: "no tiles"},
		{name: "a colorized version beside it", videos: []pictureEvidence{inColor, gray}, want: "98% of the pictures have no color"},
		{name: "four fifths", videos: []pictureEvidence{{pictures: 500, colorless: 400}},
			want: "80% of the pictures have no color"},
		{name: "just under four fifths", videos: []pictureEvidence{{pictures: 500, colorless: 399}}},
		{name: "too few pictures", videos: []pictureEvidence{{pictures: 29, colorless: 29}}},
		{name: "no running time but the file's own", videos: []pictureEvidence{{pictures: 600, colorless: 588, seconds: 5400}},
			seconds: -1, want: "98% of the pictures have no color"},
		{name: "a short film", videos: []pictureEvidence{gray}, seconds: 20 * 60},
		{name: "a documentary", videos: []pictureEvidence{gray}, genres: []string{"History", "Documentary"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			subject := themeSubject{library: "house/movies", item: "movie:tmdb:1931", kind: "movies",
				seconds: cmp.Or(test.seconds, featureSeconds), genres: test.genres, pictures: test.videos}

			rows := scoreThemes(subject, blackAndWhites)

			var got string
			if len(rows) == 1 && rows[0].Theme == "black-and-white" && !rows[0].Season {
				got = rows[0].Evidence[0].Detail
			}
			if got != test.want {
				t.Errorf("themes = %+v, want the black and white one with %q", rows, test.want)
			}
		})
	}
}
