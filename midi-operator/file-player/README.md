# The file player

The file player is a program that plays any MIDI file on a MIDI clock, and an image,
`midi-operator-file-player`. A `Sequencer` runs it
([plan 05](../plans/completed/05-play-any-midi-file.md)). The guide
[Play a MIDI file](../docs/content/docs/guides/play-a-midi-file.md) is for the people who use it.

The program needs the three variables of [the drums](../drums/README.md). It plays the files in
`/files`, and reads them again when they change. When there's a directory `/list`, it
writes what it can play to `/list/sequencer.yaml`, as [Write a
sequencer](../docs/content/docs/guides/write-a-sequencer.md#play-files-of-a-person) describes.

| File | What it does |
|---|---|
| `song.go` | Turns a file into the bars of a clock: which channels, where each bar begins, how long each note is |
| `library.go` | Finds the files, and gives them names and numbers |
| `shelf.go` | Reads and loads in a goroutine of its own, so that the clock never waits for a disk |
| `player.go` | Plays on the clock, and ends each note |
| `tunes/` | Makes the two tunes of the image, which are older than any copyright |

`testdata/` has every message of a whole file. After a change that should alter them, run
`go test ./file-player -run TestAWholeFile -update`, and read the difference. For
the files that somebody else made, run the fuzz tests for a while:

```sh
go test ./midifile -run XXX -fuzz FuzzReadSong -fuzztime 5m
go test ./file-player -run XXX -fuzz FuzzArrange -fuzztime 5m
```
