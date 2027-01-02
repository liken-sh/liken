## Test patterns

A test pattern is a video with a known picture. Use one to check the
on-screen display or the screen's colors without hunting for a suitable
scene in a film. The pattern files are in the player image, so a
pattern needs no volume and no network. `white` and `bars` are
ten-minute files with a chapter every minute, so the scrubber and the
chapter marks look the same as for a film.

    apiVersion: media.liken.sh/v1alpha1
    kind: Play
    metadata:
      name: white
    spec:
      players: [theater]
      items:
        - uri: pattern://white

| Pattern | What it shows |
|---|---|
| `white` | a white screen, which is the hardest background for the dark backing behind the on-screen display |
| `bars` | the SMPTE HD color bars, which show a color error or a range error |
| `speakers` | pink noise from each speaker of a 7.1 layout in turn, with the speaker's name on the screen |

`speakers` is 40 seconds long, at one frame size, `1280x720`. It plays
pink noise for 5 seconds from each speaker in this order: front left,
center, front right, side right, back right, back left, side left, and
the subwoofer, whose noise stops at 120 Hz. Each speaker is a chapter,
so a chapter skip moves to the next speaker. On a system with fewer
than eight speakers, the downmix shows which speaker each missing
channel goes to.

To choose a frame size, add it after the pattern, as in
`pattern://bars/1920x1080`. `white` and `bars` come in every frame size
in this table:

| Frame | Shape | What it matches |
|---|---|---|
| `1280x720` | 16:9 | a 720p screen |
| `1920x1080` | 16:9 | a 1080p screen |
| `3840x2160` | 16:9 | a 4K screen |
| `2560x1080` | 21:9 | a wide 1080-row screen |
| `3840x1600` | 2.4:1 | a wide 1600-row screen |
| `1920x804` | 2.39:1 | a scope film, which letterboxes on a 16:9 screen |

When the URI gives no frame size, the operator picks the largest one
that has the same shape as the `Player`'s screen and fits the canvas
size that the screen's `Display` reports. When no frame size has the
screen's shape, or the operator does not know the screen yet, the
pattern plays at `1920x1080` and `mpv` scales it. The operator picks
the frame size when it creates the playback pod, so a later mode change
on the `Display` does not affect a run that is already playing.

## How subtitles look

Every subtitle track ends its last line on the same screen row, at the
same text size, so subtitles do not change place or size from one title
to the next. On a film with black bars, that row is in the lower bar.
On a title that fills the screen, it is over the picture, 34 pixels
above the bottom of a screen that is 720 pixels tall, scaled to the
real height.

The style is the same in every `Play`, whatever the subtitle mode,
because a person can turn subtitles on from the on-screen display. It
is Noto Sans in white, with a black outline and no shadow. For a
character that Noto Sans does not have, such as a Japanese or an Arabic
one, `mpv` uses the Noto font of that script, in the same size. Scripts
that put letters under each other, such as Tibetan, Burmese, and
Javanese, are a sixth smaller, so that two lines do not touch. No field
of a `Play`, a `Player`, or a `MediaPreferences` changes the style.

How a track takes the style depends on its kind:

- **Plain text**, such as SubRip, takes the whole style from `mpv`.
- **ASS** tracks have their own fonts, sizes, and colors. The display
  makes `mpv` draw the dialogue in the house style, and it moves the
  dialogue to the house row from the script's own bottom margin. Each
  line keeps its side of the screen and its italics, and a sign that
  the script places at a fixed point stays on the thing it labels.
- **Image** tracks, the PGS tracks of a Blu-ray and the VobSub tracks
  of a DVD, are pictures of text, so they keep the disc's font. The
  display moves each cue to the house row and shrinks it so that a
  line is as tall as a line of house text.

A cue of two or more lines of a text track would cross from the house
row into the picture, because it grows up from that row. So the
display gives `mpv` its own copy of the selected text track, in which
each such cue has a bottom margin of its own. The copy is a file in the
playback pod's own scratch volume, which is deleted with the pod. `mpv`
then draws the cue in its place from its first frame. On a film with a
lower bar, the cue is centred in the bar when the bar has room for the
whole cue and 12 rows of black above and below it on a 1080-row
screen. That is the case for two lines on a film of about 2.31:1 or
wider, such as a 2.39:1 film. Otherwise the cue is raised until it ends
just above the bottom of the picture. On a title that fills the screen,
no cue moves. A cue of one line of the copy is drawn on the same rows as
the same cue of the original. The track panel shows the original track,
and the copy has its title and language.

Some films have their bars inside the encoded picture, such as a film of
2.39:1 stored as a 1920x1080 frame. `mpv` draws those black rows as
picture and reports no bar. `library-operator`'s probe measures the
active area of each video once, the rectangle of the frame that
contains picture, and the media browser sends it in
`items[].presentation.video[].activeArea`. The display adds the black
rows below the active area of the selected video track to the bar that
`mpv` reports, and places a cue of two or more lines in that bar as
above. A video with no `activeArea`, which the probe has not measured or
whose samples did not agree, keeps the bar that `mpv` reports. A film
whose shape changes, such as one with IMAX scenes, usually has the whole
frame as its active area, so in its scenes of 2.39:1 a cue of two lines
still crosses into the foot of the picture. When the probe's samples
missed its IMAX scenes, the film has the area of its wider scenes, and
in an IMAX scene a cue of two lines covers the foot of the picture.

The display reads the cues of a SubRip, ASS, or WebVTT track in a
Matroska file through the file's index, of a `mov_text` track in an MP4
file through its sample table, and of a SubRip, ASS, SSA, WebVTT, or
MicroDVD file beside the video by reading the file. Until the read
finishes, which takes a moment at the start of play, the original is
drawn and a cue of two lines crosses into the picture. The display
makes a copy only when it reads every cue of the track, so a copy never
drops a subtitle. A track in another container, a Matroska file whose
index lists no cue of the track, a file with a cue that cannot be read,
and a stream from the network
keep the house row for every cue, and the display logs why. The display counts only the line breaks in a
cue, so a long line that `mpv` wraps counts as one line. An ASS cue that
the script places itself, at the top, in the middle, or at a fixed
point, keeps its place.

An image track needs a measurement to be placed. `library-operator`'s
probe measures each image track once from a sample of its cues. The
media browser sends the result in the track's `image` field in
`items[].presentation.subtitles[]`. A track with no `image` field is
drawn where the disc placed it, at the disc's size, so its last line
ends on a different row from the other tracks. A track has no `image`
field when the probe has not measured the file yet, or when the track
had too few cues to measure. The display moves and shrinks an image
track only on a screen whose shape is 16:9, within 1%. On another
screen it draws the track as the disc placed it.

The display logs one line each time the place of the selected track
changes. The line names the track, its codec, and the four `mpv`
properties that the display set, and for an image track that it did
not move, the reason.

These cases still differ from the house row:

- A cue of two or more lines of an image track ends higher than the
  house row, because `mpv` shrinks each picture around its own centre.
- On a film with bars, a cue of two lines of an image track covers
  the foot of the picture, because the cue is a picture and the display
  cannot give it a margin of its own.
- A cue at the top of the frame has no common row. Each kind of track
  puts it somewhere else.
- A script that places an ASS cue on the left or the right keeps its
  side margin.
- Bars that are part of the encoded picture take a cue of two or more
  lines of a text track only when the item's `presentation.video` has
  the frame's active area.

## Events

The operator posts a Kubernetes `Event` on the `Play` each time its
phase changes, each time it creates the playback pod again, and when it
deletes the `Play`. `kubectl describe play` prints them. The API server
deletes an `Event` one hour after its last write, so after that hour,
read the phase, the conditions, and the operator's log.

| Reason | Type | When |
|---|---|---|
| `PlaybackStarted` | Normal | The phase moved to `Running`. |
| `PlaybackFinished` | Normal | The phase moved to `Finished`. The message gives the item and the position. |
| `PlaybackFailed` | Warning | The phase moved to `Failed` because the playback pod failed. The message is the pod's failure message. |
| `InvalidSpec` | Warning | The phase moved to `Failed` because the `Play` can never run as written: it names no `Player`, an item does not resolve, or a `Remote` that the pod needs does not exist. |
| `PodRecreated` | Warning or Normal | The operator created the playback pod again. The type is Warning when the old pod failed or is gone, and Normal when an edit to the spec changed the pod. The message gives the position where the new pod starts. |
| `ResumeBackoff` | Warning | The playback pod failed again soon after the operator created it again. The message gives the number of failures and the wait before the next attempt. |
| `Restarting`, `Running` | Warning, Normal | The `DisplayAlive` condition changed, with the condition's message. |
| `Superseded` | Normal | The operator deleted the `Play` because a newer `Play` on the same `Player` replaced it. |
| `Retired` | Normal | The operator deleted the `Play` because `ttlSecondsAfterFinished` passed after it finished. |

The operator posts `Superseded` and `Retired` on the `Player` as well,
because `kubectl describe` stops showing the `Play`'s own `Event`s when
the `Play` is deleted.

## On the bus

Each run has a commands topic, a status topic, and an availability
topic. [The media bus](/docs/reference/bus/) gives the rules that every
topic follows and lists the writers and readers of each topic.

| Topic | Writer | Retained | Carries |
|---|---|---|---|
| `plays/{namespace}/{name}/commands` | any program | no | one named command |
| `plays/{namespace}/{name}/status` | the playback pod | yes | the run's status report |
| `plays/{namespace}/{name}/availability` | the playback pod | yes | `online` or `offline` |

### `commands`

Any program, such as a phone app or a Home Assistant integration, can
publish one JSON command here to control the run. A `Remote` does not
publish here. The playback pod's command sidecar reads the `Remote`'s
events topic itself and maps each key name to one of these commands.

    {"action": "seek", "amount": -30}

`action` is one of the words in the table below. Only `seek` and
`chapter` take `amount`. For `seek` it is in seconds, and for `chapter`
it is in chapters. A negative `amount` moves backward.

| Action | What it does |
|---|---|
| `pause` | switches between paused and playing |
| `play` | starts playing, and does nothing when the film is already playing |
| `hold` | pauses, and does nothing when the film is already paused |
| `stop` | ends the run, the same as exiting the display |
| `seek` | moves the playback position by `amount` seconds |
| `chapter` | moves by `amount` chapters |
| `subtitles` | switches to the next subtitle track |
| `audio` | switches to the next audio track |
| `info` | shows the file name and the position for a few seconds |
| `up`, `down`, `left`, `right`, `select`, `back` | navigate the on-screen display |
| `home` | asks the `Player`'s client to show its home page, then ends the run |

When an item sets an `appearances` file and the on-screen display is
showing, whether the film is playing or paused, the display draws a row
of cards above the skip control and the up-next chip. There is one card
for each credited person in the scene. `up`, `left`, and `right` move
the focus along the row, and `select` on a card pauses or resumes the
film.

When an item's `marks` put the playback position inside an intro, a
recap, or the credits before a post-credits scene, the display shows a
skip control, and `select` skips. An intro or recap control shows on
its own over the film only for the first 10 seconds of its span. For
the rest of the span it shows with the on-screen display: `up` or
`down` shows the display with the control focused, and the control
hides when the display hides. Skipping to a post-credits scene works
only while the on-screen display is showing. The display never skips
by itself.

The strip at the bottom of the on-screen display names the audio and
the subtitles that play, and their delay when one is set, as in
"English SDH · 0.7 s sooner". `left` and `right` move between its
stops, and `select` opens the stop's track panel on the center line of
the screen. Each row names a track: the language, written once for
each language, then for a subtitle track its kind, *full*, *SDH*,
*forced*, or *commentary*, then its title and its format. A dot marks
the track that plays. In the panel, `up` and
`down` move through the tracks, and `select` plays the focused track.
`select` on the track that plays closes the panel.

The row above the tracks sets the timing. `left` shows the track
sooner and `right` shows it later, from any row of the panel, by
0.05 s for audio and 0.1 s for subtitles, up to 5 s and 10 s each way.
To check a correction, move to that row and press `select`: the delay
goes to zero, so you see the track as the file times it, and the next
`select` sets the delay back. The on-screen display stays visible
while a panel is open.

While the on-screen display is showing, it moves the subtitles up so
that the last line of a cue stays just above whatever the display draws
at the bottom of the frame. When the display hides, the subtitles
return to the place that [How subtitles look](#how-subtitles-look)
describes: the house row, or for a cue of two or more lines, the bar
or the foot of the picture. The move does not apply to an ASS sign that the track places
at a fixed point, or to an image cue in the upper half of the picture.

`back` does the first of these that applies:

1. It closes an open track panel.
2. It cancels a scan's preview.
3. It hides the on-screen display.
4. When the display is hidden and the film is stepped back beside the
   up-next column ([`next`](#spec--next)), it returns the film to the
   whole screen, and the film keeps playing.
5. When only the video is showing, it ends the run, the same as `stop`.

The display steps the film back by asking the compositor to move the
window whose xdg `app_id` is `liken-media-video`. The display's own
window has the `app_id` `liken-media-overlay`.

Sending `play`, `hold`, or `stop` twice changes nothing. The playback
pod binds them to the key names that
the kernel's `rc-cec` keymap gives the deterministic functions of a TV
remote (HDMI-CEC 1.3a, CEC 13.13.3): `KEY_PLAYCD`, `KEY_PAUSECD`, and
`KEY_STOPCD`. The playback pod binds no power key. The operator reads
the power keys and turns the `Player` off, which publishes `stop` here
([Turning a Player off and on](/docs/reference/players/#turning-a-player-off-and-on)).
The keymap also gives the Pause-Play Function the name `KEY_PLAYPAUSE`,
which the play button of a Bluetooth remote sends too, so that key
switches between paused and playing. A `Keymap` row on the `Remote` of
the CEC adapter's input device can map the Pause-Play Function to
`KEY_PAUSECD` instead.

This topic has no volume action, because the volume belongs to the
`Player` and not to the run. The operator reads the volume keys from the
`Remote`'s events topic, and any other program publishes to the
[Player's `volume/commands` topic](/docs/reference/players/#volumecommands).
The playback pod ignores an action that it does not know. The key that
cycles the focus, `KEY_CYCLEWINDOWS`, becomes a request on the
[Remote's topics](/docs/reference/remotes/), not a command here.

### `status`

The playback pod publishes the run's status from `mpv`. It publishes a
pause, a resume, a new item, or a new track language at once, and a
change of position at most once a second. The message is retained, so a
restarted operator reads the position of a running `Play` from the
broker.

    {
      "paused": false,
      "item": 1,
      "position": "0:41:22",
      "positionVersion": "0000019b76daa800000000017d66e0c624dcc11373bbf1baba7d88a2",
      "playUID": "e6b4a7b9-fdec-4472-a523-f2b2405a6a18",
      "attempt": 1,
      "duration": "1:58:03",
      "audioLanguage": "eng",
      "subtitleLanguage": "eng",
      "pod": "5f0c7a52-8e1d-4c3b-9a27-2d6b1e4f8c90"
    }

`item` counts from 1 in the order of `spec.items`. `duration` is empty
until the player has read the item's header. `audioLanguage` and
`subtitleLanguage` are absent while no track of that kind plays. Their
values are the track's own language tags from the file, which for
Matroska are the three-letter ISO 639-2 codes, whatever form the
language preference used.

An empty `position` means that `mpv` has yet to
report a position for this item. A position of `0:00:00` means the
playhead is at the beginning.

`positionVersion` tells a reader which observation came later. Compare
the strings in byte order. A rewind has a later version and a smaller
position. The version contains 16 hexadecimal digits for Unix time in
milliseconds, 8 for a logical counter, and 32 for the writer's identity.
All digits are lowercase. A reconnect, pause, or change of language
keeps the version of the position. A client can set the annotation
`media.liken.sh/clock` on a new `Play` to start its clock after a
version the client has seen.

When the run ends, the pod publishes `ended: true`. The operator returns
the `Player` to idle at once. Stop uses the latest position the sidecar
has read from `mpv`, even if less than a second has passed since the
last report. A seek that `mpv` has yet to report cannot be saved. The
position stays fixed while the film fades. The operator keeps the
ending through the pod's `offline` message to write it into the `Play`.
When the broker is away at the end, the pod tries for 3 more seconds to
send the ending, and then exits without it.

`playUID` identifies this `Play`, `attempt` counts its playback pods
from 1, and `pod` is the sending pod's UID. The operator replaces a pod
after a device change, a crash, or an eviction. A replacement has the
same name as the old pod. Before comparing versions, match the report
against `metadata.uid`, `status.attempt`, and `status.activePodUID` on
the `Play`. These fields keep a late ending from an earlier pod from
returning the screen to idle. A pod already running during an upgrade
may report only its pod UID and no version.

The operator copies the reports into the `Play`'s status about every
10 seconds when only the position changes. An ending goes through at
once. A program that shows the position every second reads this topic.

The pod publishes an empty retained payload here when its run ends
cleanly. The operator clears the topic too, in case a pod died without
clearing it. It adds the finalizer `media.liken.sh/bus-topics` to every
`Play`. When the `Play` is deleted, the operator deletes the pod, waits
until the pod is gone, publishes an empty retained payload on `status`
and on `availability`, and then removes the finalizer. So a deleted
`Play` leaves no report on the broker.

### `availability`

The payload is `online` or `offline`, a space, and the pod's UID, for
example `offline 5f0c7a52-8e1d-4c3b-9a27-2d6b1e4f8c90`. The message is
retained, and it tells a reader whether the status report comes from a
running pod ([availability](/docs/reference/bus/#availability)). The
pod registers `offline` and its UID as its MQTT Last Will, publishes
`online` and its UID after it connects, and publishes `offline` and its
UID itself when its run ends cleanly.

The broker publishes the Last Will of a dead pod only when the pod's
MQTT keepalive runs out, which can be after the run's new pod is online.
So the operator applies the same rules to an availability message as to
a status report, and a late `offline` from the old pod does not discard
the new pod's report. It treats a message with no UID as coming from
the run's pod. Until a newly started operator's pod watch has listed the
cluster, the retained `offline` of an old pod can make it discard the
report that it read. The new pod's next report restores it.

The operator clears this topic with an empty retained payload on the
same terms as `status`: on its finalizer, after the `Play` is deleted
and its pod is gone.
