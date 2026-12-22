# 98, Recording a practice session

Proposed on 2026-12-19. [The first build](#the-first-build) was built on
2026-12-21, as `studio-operator` and `recording-operator`. A screen for a
computer with a keyboard was built on the same day, as
[`recording-operator` plan 01](../recording-operator/plans/completed/01-a-screen-with-a-space-bar.md).
Its space bar starts and stops a session, and it shows the levels. Nothing
else in this plan is built.

On 2026-12-19 we added the proposed studio screens, their MQTT
bus, and a use for `input-operator` on a rack with two touchscreens.

On 2026-12-21 we tested the mixer's USB audio on a `liken` machine
and settled the scope of [the first build](#the-first-build). Where
that section differs from the rest of this plan, that section wins.

By the time you put down your instrument and press record, you've
missed the phrase you wanted to hear again. You should be able to
arm a recorder before practice, play through several takes, and
find each instrument on its own track afterward.

## The first build

We'll start with an unattended multitrack recorder. You arm it, play,
and disarm it, and later you open the tracks in a DAW. The live mix
will never pass through `liken`, so you can unplug the recording
machine during practice without anyone hearing it.

- **`studio-operator`** will describe the wiring: named channels,
  nested groups of channels, and the mixer. It will read from the
  mixer and never change it. See its [design](../studio-operator/plans/00-design.md).
- **`recording-operator`** will run one session for each `Recording`
  and archive the audio. See its [design](../recording-operator/plans/00-design.md).

A `Recording` will save audio continuously from arming to disarming,
and markers will identify the moments you want to revisit. We chose
this over separate takes because a recorder that waits for a trigger
can miss the phrase you wanted. Continuous audio also makes pre-roll,
signal triggers, and the wake word unnecessary for this build.

The archive will hold one mono WAV file for each channel, including
both sides of a stereo pair. Every file of a session will start at
the same moment, so the tracks line up when you import them.

These parts will come later, each with its own plan: the MQTT bus,
`studio-screen`, `input-operator` and the rack touchscreens, and a
kind that creates a `Recording` when you turn on the mixer.

On 2026-12-21 a Behringer XR18 connected by USB appeared as one
`Source` with 18 capture channels at 24 bits and 48 kHz. A microphone
on channel 11 registered on that channel. We measured levels only and
saved no audio.

## The studio and the recording

`studio-operator` will publish the wiring of a `Studio`. Each named input
will identify a [`Source` from `audio-operator` plan 07](../audio-operator/plans/completed/07-sinks-and-sources.md)
and the channels it uses. If you move a cable, you'll update the
wiring in one place. The mixer may have a control connection
separate from its USB audio interface. Arming the recorder will
leave the live mix alone, including gain, routing, and mutes.

For example, the [Behringer XR18](https://www.behringer.com/en/products/0605-AAD)
accepts mixer commands over Ethernet or Wi-Fi and sends up to
18 channels of audio over USB. The recorder will run on the node
connected to the mixer by USB. A control panel can be in another room.

A `Recording` will name a `Studio` and describe one session from
the time you arm the recorder until you disarm it. Like a `Play` in
[`media-operator` plan 01](../media-operator/plans/completed/01-a-play-becomes-a-pod.md),
it will run on the machine with the hardware. `recording-operator`
will create a recorder pod with a claim on each `Source` it needs.
The pod will read directly from PipeWire. Streaming from the audio
capture API would make a take depend on the network.

You'll name each track and choose its studio input. For example,
suppose the guitar uses channel 1 of a USB interface, the piano
uses channels 2 and 3, and a room microphone uses channel 4.
Choosing guitar and piano will give you two tracks, one mono and
one stereo. The track list will determine the count.

## Starting a take

You'll be able to record the whole practice continuously or leave
the recorder armed between takes. The pod will keep its claims so
the first note won't have to wait for Kubernetes to start a pod.
The session will report whether the recorder is listening for a
trigger or saving a take.

A physical button or a software command will let you start and
stop a take. For a hands-free start, you'll be able to choose a
signal on selected inputs or opt into local wake word detection.
For example, the recorder could listen to the room microphone for
the wake word without saving a microphone track.

With pre-roll enabled, the recorder will keep a rolling buffer of
the selected tracks in memory while armed. You'll choose how much audio
to keep before the trigger. For example, two seconds of pre-roll
will let you hear the attack of the first note even if the guitar
signal crosses the threshold partway through it.

## Watching and controlling a take

You'll be able to put level meters where you can see them while
you play and transport controls within reach on another machine.
The controls will let you start and stop takes and drop a marker
when you hear a passage you want to revisit.

A Rust program, `studio-screen`, will draw either view or both.
Each screen pod will claim its own output through
[`display-operator`](../display-operator/README.md).
Like [`media-browser`](../library-operator/media-browser/Cargo.toml),
it will use `iced` and `wgpu` on Wayland, with the colors and fonts
from [`liken-iced`](../brand/README.md#artwork-and-layout).
We could add views for mixer controls and playback later.

The studio will have a dedicated [`Broker` from `mqtt-operator`](../mqtt-operator/README.md).
Pressing a footswitch and tapping Record on a screen will send
the same command over MQTT. The recorder will announce when a
take starts. It will publish whether it's armed or recording,
the take number, elapsed time, and free space in the outbox.
The broker will retain the current state for screens that join
midway. The recorder will ignore stale commands after a reconnect.
Audio will stay off MQTT. If the broker goes down, the recorder
will keep writing locally and screens will show the lost connection.

For the meters, the recorder will publish the highest level on
each channel since the previous update. That way a short drum hit
between updates will still register. Each screen will draw the
decay locally. It won't replay old peaks on reconnect.

## Two screens in the rack

The [Densitron UReady](https://www.densitron.com/product/control-panels/2ru/2ru-touchscreen-monitor-dm-163bd-mpgr06/)
shows how much fits across a 19-inch rack in 2U. We could put two
[Waveshare 7.9-inch touchscreens](https://www.waveshare.com/wiki/7.9inch_HDMI_LCD)
side by side in a metal blank with a 3D-printed bezel for each.
Each panel will need an independent video output for HDMI and a
USB connection for touch. In landscape each will show 1280 × 400
pixels.

The left panel could show 18 labeled meters with peak holds and
clipping indicators. The right could show a scrolling waveform,
take number, elapsed time, and large buttons to record, stop, and
mark a passage. The recorder will work without either screen.

### Which panel did you touch?

[Root plan 74](completed/74-astrophotography.md#adjacent-work-this-plan-does-not-cover)
raised the idea of an `input-operator` for controllers that several
applications could use. Two identical touchscreens give it another
job. Linux sees two video outputs and two USB input devices. The
order in which they appear won't tell us which goes with which.

We propose that `input-operator` publish the touch devices and
their pairing with display outputs. `display-operator` will use
that pairing to give Weston the right device for each output.
Weston will deliver touches to the window under the finger, with
coordinates that follow the rotation of the screen. A separate
plan will cover device claims and how Weston will get a
[Wayland seat](../display-operator/plans/open-problems/the-compositor-advertises-no-seat.md).

## Keeping the takes

A `Recording` will name two volume claims, one for an outbox on
the recorder's node and one for the permanent archive. As in
[`astrophotography-operator` plan 03](../astrophotography-operator/plans/completed/03-promotion-to-the-archive.md),
the recorder will write to the outbox first. A slow archive won't
interrupt a take while the outbox has space. If the outbox fills,
the recorder will report the interruption and keep the audio it
has already saved.

`recording-operator` will copy finished takes to the archive,
grouping the tracks by session and take. It will verify each copy
before removing the local audio. Disarming will release the
hardware. Pending takes will survive a restart, and the operator
will retry failed copies even after the session ends.

## Open questions

- When, if ever, should a quiet passage end a take automatically?
- How much space should the recorder reserve before arming, and
  how will you know when the outbox is nearly full?

## How we'll prove it

Before we connect any studio hardware, we'll run `studio-screen`
on a laptop with synthetic peaks and session messages. We'll check
that a brief peak registers and falls away and that a screen
joining during a take shows the right take number.

On the rack we'll reboot, then unplug both USB touch cables and
reconnect them to their original ports in reverse order. We'll
tap the corners of each view to check the rotation and confirm
that only the intended view responds. We'll
interrupt MQTT during a take and check for gaps in the audio and
stale commands when the screens reconnect.

We'll feed distinct sounds to the guitar and piano inputs and
record both continuously and in separate takes. We'll try each
trigger, check the first note with pre-roll, and listen for the
correct channels on each track. We'll check that the live mix
stays the same and that the archive has no room microphone track.

We'll disconnect the archive, record two takes, disarm, and
restart the operator. After reconnecting the archive, we'll
compare each archived track with its original and check that
each take appears once.
