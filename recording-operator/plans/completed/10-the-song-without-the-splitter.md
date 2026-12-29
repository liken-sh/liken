# 10, The song without the splitter

Proposed and built on 2026-12-28. A fake mixer proved it. It has not run with a real mixer yet.

## The problem

A song that is split comes some seconds after the phone. That is fine for a song, and wrong for a video with a lesson, where the sound has to fit the picture. Today a person makes three settings on the mixer to hear the phone directly, and the same three to go back. One of them mutes the channels that the computer plays on, so the layers of a song and the click are silent too, and nothing says so.

## The design

**The mute of the phone is the switch.** While the mixer mutes the channels of the backing track, the splitter plays the song. While it doesn't, people hear the phone itself, and the splitter rests. Nothing else stores the choice, so the key, `kubectl`, and the mixer's own app can't disagree, it outlives a restart, and nobody hears the song twice.

- **The key `S`** on the main page changes the mode, with a session and without. It mutes the backing track's channels, or ends their mute, with the command of `studio-operator` plan 03. On the way to the split song, it also ends the mute of the inputs that take the playback channels, because the press asks to hear them. It never mutes those inputs.
- **`control` tells the splitter** what the mixer says, beside the parts that are out. Until the mixer has reported the mute, `control` sends no mode, so a restart of `control` leaves the splitter in the one that it has. A splitter that starts then splits the song. A mixer that never reports one has no key, and its song is always split, as before.
- **The splitter rests** in the new state `direct`: it plays nothing, drops what it hears, and runs no step of the model. When the mode changes back in the middle of a song, it starts with the sound of that moment. So there is silence for as long as the delay is, with the countdown on the screen, and then the song goes on where it was. A person loses no part of the song and hears no part twice.
- **The screen** says `direct` in the row of the phone. The line of the parts stays in its place and is dim, and its keys do nothing, because no part can be taken out. The foot has `S`, with the name of the other mode: `direct` or `split`.
- **A muted playback is a message on the screen,** when somebody is about to need it: on the main page while a song is split, and on the page of a song when it plays. It has the name of the entry of `playback`, as in `The mixer mutes computer`, so a person can give the entry the name that they call the machine.
- `spec.layers.playback` and the `playback` of the backing track name entries of `Studio.spec.playback` (`studio-operator` plan 04). `spec.layers.backingTrack` goes away.

In the mode `direct`, a session saves the phone's own channels, when `spec.channels` selects them. It also has the files of the song and its parts, with silence for that time, so that every file stays in time with the tracks when the mode changes in the middle of a session. `session.yaml` still lists the parts that were out, and doesn't name the mode.

## What was set aside

- **A field in the `Recorder` for the mode.** It would be a second place for a fact that the mixer has, and somebody at the mixer's app would leave the two in disagreement.
- **Mute the playback channels in the mode `direct`.** The layers and the click go out there too.
- **Keep the splitter running, and change over at once.** The song then jumps back by the delay, and the model uses 6 processors for hours of video that nobody splits.

## The proof

Unit tests of the key, of what the splitter gets, and of the splitter's change of mode in the middle of a song. By hand on a real mixer: a song from the phone, `S` twice, and a click from the page of a song in both modes.
