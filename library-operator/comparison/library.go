package main

// library.go makes the library that both programs work on: what each title is
// to the providers, and the files of it on the volume. The same seed and the
// same size make the same bytes.

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// How many titles the library has.
type librarySize struct {
	Name     string
	Films    int
	Series   int
	Episodes int
	People   int
	// Whether the volume has an entry that the walk can't read, so each walk is
	// incomplete and no phase after it works.
	Unreadable bool
	// Whether most videos have a complete record in probe.yaml, as they have
	// after the first weeks of a library. A phase that reads the videos ends
	// after 15 minutes, and two programs that are cut off there differ.
	Probed bool
}

// The small library has each hard title once and each form of a folder, and
// is what CI compares. The large one is as large as a real library.
var librarySizes = map[string]librarySize{
	"small":      {Name: "small", Films: 64, Series: 12, Episodes: 70, People: 60},
	"unreadable": {Name: "unreadable", Films: 20, Series: 4, Episodes: 12, People: 21, Unreadable: true},
	"large":      {Name: "large", Films: 1750, Series: 150, Episodes: 8580, People: 6000, Probed: true},
}

type film struct {
	N        int
	Title    string
	Original string
	Year     int
	TMDb     int
	IMDb     string
	TVDb     int
	Minutes  int
	Cast     []int // places in the people of the world
	Path     string
}

type series struct {
	N        int
	Title    string
	Year     int
	TMDb     int
	IMDb     string
	TVDb     int
	TVmaze   int
	Cast     []int
	Path     string
	Episodes []episode
}

type episode struct {
	Season, Number int
	Title          string
	Aired          string
	IMDb           string
}

// world is everything that the library is about. The providers answer from it.
type world struct {
	Size   librarySize
	Seed   uint64
	People []person
	Films  []film
	Series []series
}

// hasIntended says whether the library has the files with a name that isn't
// UTF-8 and the ledgers of a later release. The two programs treat those
// differently on purpose, and testdata/intended.json lists each count that
// follows from them, so only one library has them.
func (w *world) hasIntended() bool { return w.Size.Name == "small" && w.Seed == 1 }

func makeWorld(size librarySize, seed uint64) *world {
	rng := rand.New(rand.NewPCG(seed, 1))
	w := &world{Size: size, Seed: seed, People: inventPeople(rng, size.People)}
	cast := func() []int {
		held := make([]int, 2+rng.IntN(5))
		for at := range held {
			held[at] = rng.IntN(len(w.People))
		}
		return held
	}
	for n := range size.Films {
		one := film{N: n, Title: inventedTitle(rng, n), Year: 1930 + rng.IntN(97), TMDb: 1000 + n, IMDb: fmt.Sprintf("tt%07d", 9000000+n),
			TVDb: 300000 + n, Minutes: 8 + rng.IntN(170), Cast: cast()}
		one.Original = one.Title
		if n%7 == 3 {
			one.Original = "Le " + one.Title + " d'été"
		}
		w.Films = append(w.Films, one)
	}
	left := size.Episodes
	for n := range size.Series {
		one := series{N: n, Title: inventedTitle(rng, (n*3)%len(hardTitles)+(n/10)*200), Year: 1960 + rng.IntN(66), TMDb: 70000 + n,
			IMDb: fmt.Sprintf("tt%07d", 9500000+n*1000), TVDb: 800000 + n, TVmaze: 4000 + n, Cast: cast()}
		count := left / (size.Series - n)
		left -= count
		season, number := 1, 0
		if n%4 == 1 {
			season = 0 // specials
		}
		for at := range count {
			if number++; number > 3+(n+season)%12 {
				season, number = season+1, 1
			}
			one.Episodes = append(one.Episodes, episode{Season: season, Number: number, Title: inventedTitle(rng, 40+at),
				Aired: fmt.Sprintf("%d-%02d-%02d", one.Year+season, 1+at%12, 1+at%28), IMDb: fmt.Sprintf("tt%07d", 9500001+n*1000+at)})
		}
		w.Series = append(w.Series, one)
	}
	return w
}

// volume writes the files of the library under one directory. The first
// failure stays, so the code that writes a hundred files has one check at its
// end.
type volume struct {
	root  string
	rng   *rand.Rand
	files int
	err   error
	// The folders that get a probe.yaml once their videos have their times.
	probed []string
}

// The people of a home who own the files on a share.
const (
	shareUser  = 1000
	shareGroup = 1000
)

func (v *volume) fail(err error) {
	if v.err == nil && err != nil {
		v.err = err
	}
}

// write makes one file with its directories. Its time is between 2019 and
// 2026, before the clock of every run.
func (v *volume) write(path string, data []byte) {
	full := filepath.Join(v.root, path)
	v.fail(os.MkdirAll(filepath.Dir(full), 0o755))
	v.fail(os.WriteFile(full, data, 0o644))
	v.files++
}

func (v *volume) text(path, text string) { v.write(path, []byte(text)) }

// settle gives every file and directory its owner, mode, and time. The
// children come before their directory, because each of them changes its time.
func (v *volume) settle() error {
	var paths []string
	v.fail(filepath.WalkDir(v.root, func(path string, _ os.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	}))
	for at := len(paths) - 1; at >= 0; at-- {
		path := paths[at]
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		user, group := shareUser, shareGroup
		if at%23 == 7 {
			user, group = 0, 0
		}
		if at%31 == 9 {
			user, group = 1001, 1002
		}
		v.fail(os.Lchown(path, user, group))
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		mode := os.FileMode(0o644)
		if info.IsDir() {
			mode = 0o755
		}
		if at%13 == 5 {
			mode |= 0o020
		}
		if at%17 == 3 && info.IsDir() {
			mode |= 0o2000 | os.ModeSetgid
		}
		v.fail(os.Chmod(path, mode))
		when := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(at*7919%(7*365*24*3600)) * time.Second).Add(time.Duration(at%1000) * time.Millisecond)
		if strings.Contains(path, "-fresh") {
			when = runClock.Add(-time.Hour)
		}
		v.fail(os.Chtimes(path, when, when))
	}
	return v.err
}

// makeVolume writes the claim `media`, which has one directory for each
// library, as the Jobs in testdata/jobs.json name them.
func makeVolume(w *world, root string) error {
	v := w.write(root)
	if err := v.settle(); err != nil {
		return err
	}
	for _, folder := range v.probed {
		v.fail(writeProbes(folder))
	}
	return v.err
}

func (w *world) write(root string) *volume {
	v := &volume{root: root, rng: rand.New(rand.NewPCG(w.Seed, 2))}
	for n := range w.Films {
		w.writeFilm(v, &w.Films[n])
	}
	w.writeOddFolders(v)
	for n := range w.Series {
		w.writeSeries(v, &w.Series[n])
	}
	w.writeStore(v)
	w.writeFranchises(v)
	if w.Size.Unreadable {
		w.writeUnreadable(v)
	}
	if w.Size.Probed {
		v.placeProbes()
	}
	return v
}

// placeFolders gives each title its folder with no file written, for a run
// that has the volume already.
func (w *world) placeFolders() {
	for n := range w.Films {
		w.Films[n].Path = filmFolder(&w.Films[n])
	}
	for n := range w.Series {
		w.Series[n].Path = seriesFolder(&w.Series[n])
	}
}

// picture is a JPEG of one color with some noise, so two pictures differ.
func picture(rng *rand.Rand, width, height int, gray bool) []byte {
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	base := color.RGBA{R: uint8(40 + rng.IntN(200)), G: uint8(40 + rng.IntN(200)), B: uint8(40 + rng.IntN(200)), A: 255}
	for y := range height {
		for x := range width {
			shade := base
			shade.R += uint8(x * 40 / width)
			shade.B += uint8(y * 40 / height)
			if gray {
				shade.G, shade.B = shade.R, shade.R
			}
			canvas.SetRGBA(x, y, shade)
		}
	}
	var out bytes.Buffer
	_ = jpeg.Encode(&out, canvas, &jpeg.Options{Quality: 60})
	return out.Bytes()
}
