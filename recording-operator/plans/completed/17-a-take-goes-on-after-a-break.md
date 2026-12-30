# 17, A take goes on after a break

Proposed and built on 2026-12-30.

When the audio interface loses sound for a moment, the files of a session have less sound
than time passed. The clock of the room goes on, so `status.tempo` gets another entry with
the same tempo that says where the bars go on in the files. A song has one grid. When
somebody opened such a session as a song, the lines and the click were late from the first
break on, by the time that was lost until then.

## The design

The sound moves and the grid stays. A take can have `breaks`:

```yaml
takes:
  - id: t1
    from: 264000
    frames: 14136000
    at: 0
    breaks:
      - { from: 4866720, at: 4607520 }
```

From frame 4866720 of the files on, the take is at frame 4607520 of the song. `from` and
`at` mean the same as those of the take. `frames` still counts all frames of the take in the
files. The layer is silent for the time that was lost, and the player fades out and in there
as it does at the edge of every piece.

`control` makes the breaks when it opens a session with a clock, from the entries of
`status.tempo`. All layers get the same ones, because one interface recorded them. Nobody
knows where exactly the sound was lost, only that it was before the beat of the entry. The
cut is 10 ms before that beat, so the hit on it sounds in full.

`Song.Pieces` in `recording/pieces.go` turns breaks into pieces. It is the only code that
knows both, and the player gets more pieces than before and no new field. An older take
under this one doesn't sound in the silence of a break.

A session without a clock has no bars that could be wrong, and no entry that tells of a
loss. It opens as before. So does a song that somebody saved before this plan.

## What we set aside

- **A take for each part.** It needs no new field, because a take can be `over` another
  one. But the page then shows "take 3 of 3" for a layer that somebody played once, and `T`, `X`,
  and `I` each act on a part of it.
- **A mark that says which takes belong together.** Every key and every count would have
  to look at it, and a program that doesn't know the mark still shows parts.
- **A grid that moves with the files.** The player, the click, the page, and the sections
  read one grid. The recorded sound would also still be too short, so a new layer that
  somebody plays with an even beat wouldn't fit it.
