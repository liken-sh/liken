// The worker on the libraries of recorded runs, with a shell script that
// loads no model in the place of the program.

use std::fs;

use appearances::worker::{self, FACT};
use work::recorded::runs;
use work::tool::Tool;

// What the script does, as the recorded runs did: it notes its call, and
// writes the record or prints the match of the run, or fails without one.
const SCRIPT: &str = r#"
echo "$*" >> "$here/calls"
for last; do :; done
case "$1" in
detect)
  case "$*" in *--hwaccel*) refused=$(cat "$here/refused") ;; esac
  if [ -n "$refused" ] || [ ! -s "$here/detect" ]; then
    echo 'appearances: ffmpeg exited with exit status: 1' >&2
    exit 1
  fi
  folder=$(dirname "$last")/.liken/appearances
  mkdir -p "$folder"
  cp "$here/detect" "$folder/$(basename "$last").jsonl"
  ;;
match)
  if [ ! -s "$here/match" ]; then
    echo 'appearances: no .contributors/ folder at or above the title' >&2
    exit 1
  fi
  cat "$here/match"
  ;;
esac
"#;

// The words that a recorded line and a line of the program have in common.
// The errors of a JSON reader and of a stop read in another way.
fn as_now(line: &str) -> String {
    let line = line.replace("context canceled", "the container was told to stop");
    match line.find("reading a sample of ") {
        Some(at) => line[..at].into(),
        None => line,
    }
}

#[test]
fn each_recorded_run_gives_the_same_files_calls_and_lines() {
    for run in runs(include_str!("../testdata/worker.json")) {
        run.replay(FACT, as_now, |work, video, place| {
            let scratch = &place.scratch;
            for (name, text) in [
                ("face_detection_yunet_2023mar.onnx", "detector"),
                ("face_recognition_sface_2021dec.onnx", "embedder"),
                ("detect", &run.detect),
                ("refused", &run.tool),
                ("match", &run.matched),
            ] {
                fs::write(scratch.join(name), text).unwrap();
            }
            let script = format!("here='{}'\n{SCRIPT}", scratch.display());
            let tool = Tool::at(FACT, place.script("appearances", &script));

            worker::work(work, video, &tool, scratch, &place.devices);

            let called = fs::read_to_string(scratch.join("calls")).unwrap_or_default();
            let called: Vec<_> = called.lines().map(|line| place.hide(line)).collect();
            assert_eq!(called, run.calls, "{}: the calls", run.name);
        });
    }
}
