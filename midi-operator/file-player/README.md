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
| `song.rs` | Turns a file into the bars of a clock: which channels, where each bar begins, how long each note is |
| `walk.rs`, `library.rs`, `names.rs` | Find the files, read them, and give them names and numbers |
| `shelf.rs`, `watch.rs`, `tend.rs` | Read and load in a thread of its own when a file changes, so that the clock never waits for a disk |
| `player.rs` | Plays on the clock, and ends each note |
| `tunes.rs` | Makes the two tunes of the image, which are older than any copyright |

`testdata/arrangements.txt` has MIDI files, also broken ones, with the bars that they become.
`testdata/recordings.txt` has what the program wrote, to the nanosecond, while a clock ran and
files changed.
