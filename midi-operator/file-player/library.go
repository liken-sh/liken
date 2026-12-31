package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

// The files can be anybody's, so each thing that we count has an end.
const (
	mostSongs = 128 // the numbers of a Program Change
	// largestFile is some 200,000 notes. The largest songs have a tenth of it.
	largestFile = 2 << 20
	mostEntries = 10_000 // files and directories of any kind
	mostRead    = 1_000  // MIDI files
	deepest     = 8      // directories in each other
	mostRefused = 50
	longestList = 60_000 // bytes. The operator reads 64 KiB.
	longestName = 63     // the limit of spec.pattern
)

// An entry is a file that can play, as the operator and the page show it.
type entry struct {
	path        string
	name, style string
	program     int
	song        *song // without its notes
}

// A refusal is a file that can't play, and why.
type refusal struct{ file, why string }

// A library is every file below a directory.
type library struct {
	entries []entry // in the order of their paths
	refused []refusal
}

// numbers returns the number of each file. A file keeps it while it exists, because the
// operator says the number again in each bar.
func (l library) numbers() map[string]int {
	numbers := map[string]int{}
	for _, each := range l.entries {
		numbers[each.path] = each.program
	}
	return numbers
}

// readLibrary reads every MIDI file below a directory, for a Sequencer on a channel.
// The files in known keep their numbers. No new file gets a number in used,
// if there are others. watch is called with each directory before it's read.
func readLibrary(directory string, channel int, known map[string]int, used *[mostSongs + 1]bool, watch func(directory string)) library {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return library{refused: []refusal{{directory, reasonOf(err)}}}
	}
	defer root.Close()
	w := walk{root: root, watch: func(name string) { watch(path.Join(directory, name)) }, seen: map[[2]uint64]bool{}}
	w.directory(".", 0)
	l := library{refused: w.refused}
	slices.SortFunc(w.files, inOrder)
	if len(w.files) > mostRead {
		l.refused = append(l.refused, refusal{w.files[mostRead], fmt.Sprintf("%s has %d MIDI files, and only the first %d are read", directory, len(w.files), mostRead)})
		w.files = w.files[:mostRead]
	}
	names, numbers := namesOf(w.files), [mostSongs + 1]bool{}
	free := mostSongs
	for _, file := range w.files {
		if number := known[file]; number != 0 {
			numbers[number] = true
			free--
		}
	}
	for _, file := range w.files {
		number := known[file]
		if number == 0 && free == 0 {
			l.refused = append(l.refused, refusal{file, fmt.Sprintf("a Sequencer can have %d patterns, and other files have them", mostSongs)})
			continue
		}
		s, err := readSong(root, file, channel)
		if err != nil {
			l.refused = append(l.refused, refusal{file, reasonOf(err)})
			continue
		}
		if number == 0 {
			free--
		}
		s.notes, s.first = nil, nil
		l.entries = append(l.entries, entry{path: file, name: names[file], program: number, style: folderOf(file), song: s})
	}
	for index := range l.entries {
		e := &l.entries[index]
		if e.program == 0 {
			e.program = freeNumber(numbers, *used)
			numbers[e.program] = true
		}
		used[e.program] = true
	}
	// The first file plays without a choice, so it's one that sounds.
	silent := func(e entry) bool { return e.song.isSilent() }
	sounding := func(e entry) bool { return !e.song.isSilent() }
	l.entries = append(slices.DeleteFunc(slices.Clone(l.entries), silent), slices.DeleteFunc(l.entries, sounding)...)
	return l
}

// inOrder puts the files of one directory together, and the ones in none first.
func inOrder(a, b string) int {
	return cmp.Or(cmp.Compare(strings.Trim(path.Dir(a), "."), strings.Trim(path.Dir(b), ".")), cmp.Compare(a, b))
}

// freeNumber returns the lowest number that no file has, and one that no file ever
// had if there is one. The operator can still say the number of a file that is gone.
func freeNumber(numbers, used [mostSongs + 1]bool) int {
	for number := 1; number <= mostSongs; number++ {
		if !numbers[number] && !used[number] {
			return number
		}
	}
	return 1 + slices.Index(numbers[1:], false)
}

func folderOf(file string) string { return slug(path.Base(path.Dir(file))) }

// namesOf returns the name of each file. It comes from the files alone, also those that
// can't play, and not from which came first. So two Sequencers with the same files have
// the same names, and so has the next pod. A name that files in several folders have
// gets the folder into it.
func namesOf(files []string) map[string]string {
	plain := map[string]string{}
	folders := map[string]map[string]bool{}
	for _, file := range files {
		name := cmp.Or(slug(strings.TrimSuffix(path.Base(file), path.Ext(file))), "song")
		plain[file] = name
		if folders[name] == nil {
			folders[name] = map[string]bool{}
		}
		folders[name][folderOf(file)] = true
	}
	names, taken := map[string]string{}, map[string]bool{}
	for _, file := range files {
		name := plain[file]
		if folder := folderOf(file); folder != "" && len(folders[name]) > 1 {
			// A long folder leaves room for the name.
			name = strings.TrimRight(cutTo(strings.TrimRight(cutTo(folder, longestName/2), "-")+"-"+name, longestName), "-")
		}
		names[file] = freeName(name, taken)
		taken[names[file]] = true
	}
	return names
}

// saysDrums reports whether the name of a file, or of a folder, says that it's drums.
// A song about a drummer isn't.
func saysDrums(file string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(slug(strings.ReplaceAll(file, "/", " ")), func(r rune) bool { return r == '-' }), func(word string) bool {
		return strings.HasPrefix(word, "drum") && !strings.HasPrefix(word, "drummer")
	})
}

// freeName adds a number to a name that another file has.
func freeName(name string, taken map[string]bool) string {
	free := name
	for number := 2; taken[free]; number++ {
		end := fmt.Sprintf("-%d", number)
		free = strings.TrimRight(cutTo(name, longestName-len(end)), "-") + end
	}
	return free
}

// slug makes a name that is easy to type: letters and digits, with a hyphen for
// anything between them. The page shows the hyphens as spaces.
func slug(name string) string {
	var made strings.Builder
	gap := false
	for _, r := range strings.ToLower(name) {
		switch {
		case unicode.Is(unicode.Mn, r) || r == '\'' || r == '’' || r == utf8.RuneError:
			// The accent of a letter can be a sign of its own.
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if gap && made.Len() > 0 {
				made.WriteByte('-')
			}
			gap = false
			made.WriteRune(r)
		default:
			gap = true
		}
	}
	return strings.TrimRight(cutTo(made.String(), longestName), "-")
}

// cutTo cuts a text between two letters.
func cutTo(text string, length int) string {
	if len(text) <= length {
		return text
	}
	for length > 0 && !utf8.RuneStart(text[length]) {
		length--
	}
	return text[:length]
}

// A walk finds the MIDI files below a directory. It follows links, because the files
// of a ConfigMap are links, and the root lets none lead outside.
type walk struct {
	root    *os.Root
	watch   func(name string)
	seen    map[[2]uint64]bool // the directories, by device and inode
	entries int
	files   []string
	refused []refusal
}

func (w *walk) directory(name string, depth int) {
	w.watch(name)
	directory, err := w.root.Open(name)
	if err != nil {
		w.refused = append(w.refused, refusal{name, reasonOf(err)})
		return
	}
	defer directory.Close()
	if about, err := directory.Stat(); err == nil {
		inode, _ := about.Sys().(*syscall.Stat_t)
		at := [2]uint64{uint64(inode.Dev), inode.Ino}
		if w.seen[at] {
			return // A link leads back.
		}
		w.seen[at] = true
	}
	// ReadDir with a limit doesn't sort, and an endless directory costs no memory.
	entries, err := directory.ReadDir(max(mostEntries-w.entries, 0) + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		w.refused = append(w.refused, refusal{name, reasonOf(err)})
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	for _, each := range entries {
		if w.entries++; w.entries > mostEntries {
			if w.entries == mostEntries+1 {
				w.refused = append(w.refused, refusal{name, fmt.Sprintf("there are more than %d files, and the others aren't read", mostEntries)})
			}
			return
		}
		// Such as .git, the ..data of a ConfigMap, and the ._ files of a Mac.
		if strings.HasPrefix(each.Name(), ".") {
			continue
		}
		file := path.Join(name, each.Name())
		is := isMIDI(file)
		about, err := w.root.Stat(file)
		switch {
		case err != nil:
			if is {
				w.refused = append(w.refused, refusal{file, reasonOf(err)})
			}
		case about.IsDir():
			if depth < deepest {
				w.directory(file, depth+1)
			}
		case is:
			w.files = append(w.files, file)
		}
	}
}

func isMIDI(file string) bool {
	kind := strings.ToLower(path.Ext(file))
	return kind == ".mid" || kind == ".midi"
}

// readSong reads one file.
func readSong(root *os.Root, name string, channel int) (*song, error) {
	// The name can be of a pipe or a device, and opening one could wait.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	about, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !about.Mode().IsRegular() {
		return nil, errors.New("this isn't a file")
	}
	data, err := io.ReadAll(io.LimitReader(file, largestFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > largestFile {
		return nil, fmt.Errorf("the file has more than %d MiB, and no song is that large", largestFile>>20)
	}
	read, err := midifile.ReadSong(data)
	if err != nil {
		return nil, err
	}
	s, err := arrange(read, channel, saysDrums(name))
	if err != nil {
		return nil, err
	}
	s.path = name
	return s, nil
}

// reasonOf leaves out the path, which stands before it.
func reasonOf(err error) string {
	var at *fs.PathError
	if errors.As(err, &at) {
		return at.Err.Error()
	}
	return err.Error()
}

// describe writes the list that the operator reads. A JSON string is also one of
// YAML, whatever the name of a file has in it.
func describe(l library) string {
	var list strings.Builder
	list.WriteString("patterns:\n")
	for _, e := range l.entries {
		fmt.Fprintf(&list, "  - { name: %q, style: %q, program: %d, beats: %d, unit: %d, quarterNotesPerMinute: %d }\n",
			e.name, e.style, e.program, e.song.beats, e.song.unit, e.song.quarterNotesPerMinute)
	}
	if len(l.refused) > 0 {
		list.WriteString("refused:\n")
	}
	for _, each := range l.refused[:min(len(l.refused), mostRefused)] {
		if list.Len() > longestList {
			break
		}
		fmt.Fprintf(&list, "  - { file: %s, why: %s }\n", quoted(each.file), quoted(each.why))
	}
	return list.String()
}

func quoted(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, cutTo(text, 300))
	var written strings.Builder
	encoder := json.NewEncoder(&written)
	encoder.SetEscapeHTML(false) // An & would take 6 bytes.
	_ = encoder.Encode(text)
	return strings.TrimSpace(written.String())
}
