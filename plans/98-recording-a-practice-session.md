# 98, Recording a practice session

Proposed on 2026-12-19. Nothing is built.

By the time you put down your instrument and press record, you've
missed the phrase you wanted to hear again. You should be able to
arm a recorder before practice, play through several takes, and
find each instrument on its own track afterward.

## The studio and the recording

`studio-operator` will publish the wiring of a `Studio`. Each named input
will identify a [`Source` from `audio-operator` plan 07](../audio-operator/plans/completed/07-sinks-and-sources.md)
and the channels it uses. If you move a cable, you'll update the
wiring in one place. The mixer may have a control connection
separate from its USB audio interface. Arming the recorder will
leave the live mix alone, including gain, routing, and mutes.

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

We'll feed distinct sounds to the guitar and piano inputs and
record both continuously and in separate takes. We'll try each
trigger, check the first note with pre-roll, and listen for the
correct channels on each track. We'll check that the live mix
stays the same and that the archive has no room microphone track.

We'll disconnect the archive, record two takes, disarm, and
restart the operator. After reconnecting the archive, we'll
compare each archived track with its original and check that
each take appears once.
