# 11, Names and sections of a song

Built on 2026-12-29. Fakes of the keyboard, the player, and the API server proved it. Still
to run on a real keyboard: name a song and a layer, unplug the keyboard with a field open,
and leave a field alone for 30 seconds.

After the first songs in layers ([plan 09](09-a-song-in-layers.md)), three
things were missing. Only `kubectl` can name a song or a layer. Nothing removes a layer
that went wrong. And "flag" isn't a musician's word for a verse or a chorus. Chords are
a separate design and not part of this one.

## The keys

| Key | What it does |
| --- | --- |
| `N` | Names the selected song or session in the list, or the selected layer in a song |
| `delete` | Removes the selected layer of a song. A second press right away brings it back |
| `F` | Puts a section here. On a section, gives it the next name |
| shift with `F` | Removes the section here |

`N` doesn't work in a take, in a take that waits, or while somebody listens. The room may be
saved meanwhile: its `Recording` goes on between the takes of a song, and a field never ends
it. `delete` also works while somebody listens, but never in a take.

## The field

`N` opens a field in the place of the name. `enter` saves, `esc` cancels, and
`backspace` erases a character, or more while somebody holds it. It repeats only in a
field. In a song it is "take again", and a held key must stay one press, as `delete` does.
No other key of the page works, so `/`, the digits, and the letters only type.

```
 Naming         0:24   The space bar types. It doesn't record

   click          100 bpm · 4/4
   guitar         in 9                  ▁▃▅▃▂▁▃▅▆▃▂▁▂▃▅▃
 ▌ rhythm gui▏    now guitar 2 · in 9   ▁▂▂▃▂▁▂▃▃▂▁▁▂▂▃▂
   new layer
                                        start    chorus     0:47
 enter  save    backspace  erase                 esc  cancel
```

- A name that a person gave is in the field, to be corrected. In place of a date or an
  automatic name such as `guitar 2`, the field is empty.
- `enter` in an empty field takes a person's name away: the song shows its date, and the
  layer gets the automatic name of its input. Spaces at both ends are dropped.
- A name has at most 63 characters, the limit of `layers[].name` today.
- The row gets `typing: true` for the screen, and `name` has the text so far.

### What the kernel sends

Plan 09 set typing aside because somebody can type a password on this keyboard. So the
kernel sends the characters only while a field is open. The mask then has 53 keys: the
47 that print a character on a US keyboard, the space bar, both shift keys, `backspace`,
`enter`, and `esc`. The arrows, control, alt, and the number pad stay out.

The mask is the page's own again as soon as the field closes, at the first of these:

- **`enter` or `esc`.** `enter` doesn't wait for the API server. Without an answer in 5
  seconds, the page shows the old name and `That didn't go through. Try again`, as for
  every key.
- **30 seconds without a key.** Nothing is saved, and the page says
  `Name not saved: nothing was typed for 30 seconds`. This needs neither the API server,
  the player, nor the screen.
- **The keyboard, the row, or the page is gone.** The page says
  `Name not saved: the keyboard was disconnected` or `Name not saved: the page changed`. A
  keyboard that comes back has no open field.

When `control` ends, the kernel drops the mask with the open file, and the next `control`
begins without a field.

An open field counts as a page of its own in the queue of the keys, so a letter for the
field never acts on the song. After a field that closed by itself, no key works for 2
seconds, because somebody may still be typing and `x` throws a take away. The screen
doesn't go black while a field is open.

**Nothing that somebody types is logged.** The API server quotes a value that it refuses,
and `control` logs that answer today. Each edit sends the whole list of layers, so any of
them can quote a name. For every refused write of a `Song`, the log and the page get only the
HTTP status. A
password that somebody types and saves is in the `Song`, for everybody who can read it,
and the manual will say so.

### The space bar

`AGENTS.md` says that no key gets in the way of the space bar, and here it types a space.
It never has to stop a take, because no field opens in one. The main
page has no field. And the page says so: the state is `Naming` and not `Ready`, and the
words beside the clock say that the space bar doesn't record.

One case is left. Somebody walks up to a field that another person left open, presses
space, and plays. If the room is being saved, their sound is in the session, but it is
no take. If not, it is lost unless they look at the screen. That is why the time is only
30 seconds. A space bar that closed the field and recorded would be worse, because
`Harbor Lights` would start a count-in after `Harbor`.

The rule becomes: "The space bar records or stops on every page. Only in an open field
does it type, and no field is open in a take."

A pad ([plan 14](../14-pads-as-keys.md)) never types. The pad for the space bar closes an open
field, saves nothing of it, and records.

### Other keyboards

`control` reads places on the keyboard, and takes each for the character that a US
keyboard has there. So a name from the keys has the printable characters of ASCII. Caps
lock does nothing. On a German keyboard, `Z` and `Y` change places, and `ß` can't be
typed. People see that in the field. `kubectl` can write any name, and the page shows it.

## Names in the `Song`

`spec.title` and `layers[].name` stay, and no field says who wrote a name. As today, a
name that looks automatic for its input (`guitar`, `guitar 3`) changes when `I` gives the
take another input, and any other name stays. A new layer gets the first free number, so
after `guitar` is named `rhythm`, the next one is `guitar` again. The end of a new
layer's first take writes the automatic name once more today. It will leave a name that
somebody wrote with `kubectl` in the meantime.

**The date** stays beside the name in the list, and the header of a song gets it too:
`Harbor Lights, 28 December`. Today it is the day on which the `Song` was created. For an
old session that is the wrong day, and `control` hides that by writing the session's date
into `title`, where a name would replace it. So `status.recordings[]` gets `startedAt`,
which the operator copies from the `Recording`. The earliest one is the song's date, or
its creation without any, and the list is sorted by it. `control` stops writing dates
into `title`, and takes a `title` that is the song's own date for no title.

**An old session** becomes a `Song` only when `enter` saves a name. That also opens it,
because `control` then finds out which inputs have sound. The first write has the title
and all layers. Until then, the name waits in the open song, and closing the song drops
it. That holds for every edit: until the inputs of an old session are known, an edit waits
in the open song, and the page says `Not saved yet: looking for the inputs`. When nobody can
tell, the page says so and why. When nothing was heard in the session, a `Song` would have
no layers and would be a second entry beside the session. So the changes wait in the open
song for its first take, and the page says that. Today a key of the click creates a `Song` without layers.

## A deleted layer

`layers[].deleted` is a new boolean, and absent means `false`. The keys set it and never
flip it. The layer keeps its name, take, mute, solo, and place in the list, so `false`
brings back the same layer. `kubectl` can do that at any time, also after a restart.

On the page, the row first stays selected, dimmed, with the word `deleted`, and the foot
says `delete` `bring it back`. Any other key except `/` takes the row away, and does what
the page showed for it. So "right away" means until the next key. Then the rows below move
up and get the numbers of their new places. The selection goes to the layer that is there
now, or else to the last row. When the API server doesn't bring the layer back, the row
returns with its selection. Otherwise a second try would delete the next layer.

- **Sound:** the player doesn't load the layer, and its solo doesn't count. Otherwise a
  solo that nobody sees would silence the song.
- **The end** is that of the last layer that isn't deleted. A place after it moves back.
- **Its takes** stay in `spec.takes`, and `status.recordings` keeps their files.
- **Its name** is free for the next layer, and its `id` isn't.
- **A take that ends in it,** because `kubectl` deleted the layer in the middle, sets
  `deleted` to `false`. No attempt with sound is lost.

`thrownAway` is about one take: the layer keeps its row, and `T` and `X` still reach that
take. `deleted` hides the row with all of its takes and changes none of them.

**Without its only layer,** the song keeps its name, click, and sections, and the list
says `no layers`. The next take is a first layer again, so it decides the tempo and
replaces `grid`. So everything that asks whether a song has layers counts only those that
aren't deleted. `grid` stays in the `Song`, but it doesn't count without a layer. So
`deleted: false` also brings the bars back, which removing `grid` would lose.

## Sections

A new section goes to the nearest bar and shows its letter. The next presses of `F` name
it `verse`, `chorus`, `bridge`, `solo`, `intro`, and `outro`, and then it has only its
letter again. `F` does nothing on a name that isn't one of these, such as `verse 2` from
`kubectl`, which the key replaces today. While somebody listens, `F` only puts sections.
Removing one has its own key, because one press too many would otherwise lose the place.

A letter is free again once its section is removed and the song was closed. The comment in
`recording/song.go` promises more than the code does, and will say this.

## Renaming `spec.flags`

This changes the public API, so it is a commit of its own. It comes first and changes no
key.

- `spec.flags` becomes `spec.sections`, with the same `letter`, `name`, and `at`.
- We know of no `Song` with a flag, but the kind is released, and the API server drops a
  field that the CRD doesn't have. So `flags` stays in the CRD as the old name, until the
  next version of the API. Everything reads `sections`, or `flags` when there are none.
  The first key that changes a section writes `sections` and removes `flags`.
- `song.flags` becomes `song.sections` in the session file and in `session.yaml`. The
  recorder refuses a field that it doesn't know, so it reads both names. Otherwise a
  session that ends during an upgrade might not be archived. Files that are already in
  the archive keep `flags`.

`session.yaml` has the title, the names, and the sections as they were at the end of the
session, without the takes of a deleted layer. Later names are only in the `Song`, and a
name never moves a file.

## What we set aside

- **The keyboard's layout as a setting.** It is the right way to type `ß`, and needs the
  layouts of xkb in `control`. It can come later.
- **A space bar that records while the field is empty.** It would help the person who
  walks up, but one key would do two things in one field.
- **Typing the name of a section, or moving the cursor.** `kubectl` and `backspace` do.
- **Taking a deleted layer out of the list in the `Song`.** Its name and place would be
  only in the memory of `control`.

## How we'll prove it

Tests write the kernel's records to a pipe and read the mask that `control` asks for:

- The mask is the page's own after each way in which a field closes, also without an API
  server. No key acts on the song from the field, and space creates no `Recording`.
- No line of the log has a name that was typed, saved, canceled, or refused.
- Each edit has the same result when it runs twice, and on a newer `Song`.
- A deleted layer comes back the same, by the key, and by `kubectl` after a restart. The
  solo, the end, the numbers, and a song without layers are cases of one table.
- An old session that gets a name becomes one `Song` with its layers and the right date.
- A `Song` and a session file with `flags` still work.

The screen gets an example of each new state, and `pagekeys_test.go` presses its keys. On
a real keyboard, we name a song and a layer, unplug it with a field open, and leave a
field alone for 30 seconds. The manual, `AGENTS.md`, and the contracts in the `README.md`
files of `recorder/` and `screen/` change with the code.
