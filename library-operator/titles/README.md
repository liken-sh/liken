# titles

`titles` finds when a video's end titles start. The player shows the
up-next card at that point, and playback counts as finished once it
reaches that point. An estimate a minute late makes the viewer sit
through part of the credits. An estimate a minute early can cut off
the last scene.
[Plan 96](../plans/completed/96-end-titles-from-the-picture.md) describes
the design.

- `titles read <video>` decodes the end of the video with `ffmpeg`, one
  frame a second, finds the lines of text in each frame, reads the text
  of a frame every 8 seconds, and writes
  `.liken/titles/<video>.jsonl` beside the video. This is the expensive
  pass, and the only one that opens the video.
- `titles train --labels FILE --out FILE` fits a small model using
  readings from videos with known end-title marks. It evaluates the
  model on held-out videos and writes the model file. Training reads
  the recorded data without opening videos or loading the neural
  networks.
- `titles place <video>... --model FILE` prints, for each video, the
  second its end titles start and how sure the model is, from the
  video's reading and the model file. `--videos FILE` names more videos,
  one on each line, and `--threads N` works out the videos' signals on
  `N` threads. It takes well under a second for a video, so it runs
  again over every reading when the model changes.

Two more commands are the containers of a `Job`'s pod, and read their
settings from the environment that the operator sets:

- `titles worker` reads its video from the bus, runs `read` on it, writes
  the attempt to `.liken/titles.yaml`, and asks the operator to rescan the
  title folder. The read is a process of its own, which the worker ends
  after an hour, and the ledger gets what it wrote before it failed.
- `titles fit` makes the labels from the marks ledgers of a library, does
  what `train` does, writes the model to `.liken/titles/model.json` under
  the library's root when it places enough videos, and publishes the
  result on the bus.

Each cluster trains the placement model on its own library. The
repository includes neither a trained placement model nor a video
list.

## The runtime

`read` runs two networks on OpenVINO, through its C API. The binary
opens `libopenvino_c.so` when it starts and links nothing from OpenVINO
at build time, so `cargo build` needs no OpenVINO installation, and
`train` and `place` run with none. To run `read` on a workstation,
unpack Intel's runtime archive and point the loader at it, as
[the `appearances` README](../appearances/README.md#the-runtime)
describes.

The networks run on the CPU by default. `--device gpu` runs them on an
Intel GPU, at 32-bit precision: at the GPU's default of 16 bits, the
text detector marked text in every second of a film where the CPU
marked it in 42% of them. At 32 bits the GPU writes the same reading as
the CPU, and it is no faster than two CPU threads for these two
networks, so the CPU is the default. `--hwaccel vaapi` decodes the
video on the GPU, which is where a GPU saves time. When the GPU cannot
decode or scale the video, `read` decodes the window again in software.

The models are in one directory that `--models` or `$TITLES_MODELS`
names. [`models/pin.toml`](models/pin.toml) gives the URL, the SHA-256,
and the license of each:

| File | What it is |
|---|---|
| `text_detection_en_ppocrv3_2023may.onnx` | PP-OCRv3's text detector, as OpenCV Zoo publishes it |
| `text_recognition_ch_ppocrv4.onnx` | PP-OCRv4's text reader, as RapidOCR publishes it |
| `text_recognition_ch_ppocrv4.txt` | The reader's characters, PaddleOCR's `ppocr_keys_v1.txt` |

## The reading

`read` decodes the last `--window` seconds of the video, 900 by
default. The end titles of 95% of the films of one home library started
in their last 728 seconds, and those of 95% of its episodes in their
last 256 seconds, by the marks of two databases on 2026-11-11.

The window ends where the video stream ends, which `read` takes from
the stream's last packet. The duration that a container states can be
later, because a subtitle track can outlast the picture, and a window
measured from it can start after the last frame. When ffprobe reports
an error as it reads the end of the stream, as it does for a file that
was cut short, `read` fails with ffprobe's text and writes no reading.

The first line of `<video>.jsonl` is the header. It names the format,
`liken.sh/titles/reading/v1`, the video file's name and its `size` in
bytes, the second the video stream ends, the second the reading starts at, the two
models with the SHA-256 of each file, the device, and the size of the
decoded frames. `read` leaves a reading alone when its format, its
`size`, and its models match, and writes it again when one differs.

Each line after the header is one second:

    {"t":8432.0,"coverage":0.0031,"boxes":[[0.5,0.4722,0.0612,0.0385]],"bright":0.0113,"dark":0.9961,"change":0.0004,"lines":[["Cast",0.998,0.4722,0.0385]]}

- `boxes` holds each line of text as its center, its width, and its
  height, in shares of the frame. `coverage` is the share of the frame
  inside a box.
- `bright` is the frame's mean brightness, `dark` the share of its
  pixels that are nearly black, and `change` its mean difference from
  the frame a second before, each from 0 to 1.
- `lines` appears on frames processed by the text recognizer. For
  each line, it records the text, recognition confidence, and center
  and height as fractions of the frame's height. The recognizer runs on
  frames with detected text if it hasn't processed a frame in the
  previous 8 seconds. It reads at most the 40 largest lines.

`--records DIR` writes the readings under `DIR` in place of the
library, with each video's own directory repeated under it, for a
library that only reads. `train` and `place` take the same flag.

## The model

For each second of a reading, the model gives the probability that the
end titles have started. It reads 146 numbers: sixteen signals of the
second, and the mean of each signal over the 10, 30, and 90 seconds
before and after the second, over everything before it, and from it to
the end of the file. The signals are whether the frame holds text, how
much, how many lines, how centered, how high, and how spread they are,
how dark and how bright the frame is and how much it changed, and from
the reader the count of lines, of the names of the video's people, and
of the words that name a job, such as "directed by" and "gaffer". The
names come from two records of the `credits` fact, in the video's folder
or in the folder above it: `.liken/credits.yaml`, with the people a
screen shows, and `.liken/billing.yaml`, with every person the provider
credited. The cards of a designed title sequence name the producers,
the composer, the cinematographer, and the editor, who are only in the
billing. A name counts when its letters are in the letters of the
frame's lines, with no spaces and with its words in either order,
because a card often sets the first name over the last.

The model is the mean of four forests of 200 small decision trees, each
fitted by gradient boosting in [`src/trees.rs`](src/trees.rs) on its
own 70% of the videos. On a training set of a few hundred videos,
changing a few examples can change one forest's prediction for a
difficult video. Averaging the predictions makes the estimate less
sensitive to those changes.
The start is the second that best splits the reading into "not yet"
before it and "started" from that point to the end
([`src/changepoint.rs`](src/changepoint.rs)). The split can tolerate a
few seconds that the trees classify incorrectly. The scores across
all seconds form a distribution. `place` reports the share of that
distribution within 5 seconds of the start as its confidence.

`place` places the videos of one folder together. The episodes of a
season mostly have end titles of one length, so each video is placed
alone first, and then again with that length as a prior, when at least
three other videos of the folder were placed with a confidence of 0.8
or more. The prior has a floor, so an episode whose titles are clearly
somewhere else keeps its own start.

`--marks FILE` names a file of the form of the labels file below. A
video in it takes its mark as a second prior of the same shape. The
marks are within 3 seconds of the start for most videos and wrong by
minutes for some, so a mark that the picture agrees with sets the
second, and a mark that the picture contradicts is overruled.

## Training

`train` reads a file of labels, one video a line: the video's path, the
second its end titles start, and the name of its film or series, with
tabs between them. `titles fit` makes the same labels from the marks that
the two databases gave. `train` then:

1. Fits five models, each without a fifth of the films and series, and
   places each video with the model that did not see its film or
   series.
2. Leaves out the videos whose mark is more than 30 seconds from a
   placement the model was sure of. A mark is a time a person typed
   into a database, and some are wrong by minutes.
3. Fits five models again without those videos. From their placements
   it chooses the temperature that makes the confidence match how often
   a placement is within 10 seconds of its mark, and it measures the
   lag: the median of placement less mark, over the placements within
   30 seconds of their mark. `place` takes the lag from each start.
4. Fits the model on every video it did not leave out, and writes the
   model file.

The JSON model file uses the format `liken.sh/titles/model/v1`. It
stores the trees, temperature, and lag. `trained` records the numbers
of videos, groups, and seconds used for fitting. `held_out` reports the
share of placements from step 3 within 3, 10, and 30 seconds of their
marks. The score measures agreement with the marks, so even a correct
placement loses credit if the mark is wrong.

## The checks

`make test` runs the format check, the lints, and the unit tests. The
tests load no model and decode no video: the box finder, the text
decoder, the signals, the trees, the placement, and a whole `train` on
readings that the test writes.
