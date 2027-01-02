//! The worker on the libraries of recorded runs, with a shell script in the place of ffmpeg.

use std::fs;

use trickplay::tiles::{self, Tools};
use work::recorded::runs;

/// The words that the recorded log and the program's log have in common. Errors of the system
/// and of the YAML reader read in another way.
fn as_now(line: &str) -> String {
    for start in ["could not read the sheets of ", ": reading "] {
        if let Some(at) = line.find(start) {
            return line[..at + start.len()].into();
        }
    }
    line.replace("context canceled: ", "the container was told to stop")
}

/// A call without the random number in the name of the temporary tree, which the recorded calls
/// don't have.
fn without_number(call: String) -> String {
    let Some((before, folder)) = call.rsplit_once("-0-") else {
        return call;
    };
    let rest = folder.trim_start_matches(|c: char| c.is_ascii_digit());
    format!("{before}-0{rest}")
}

#[test]
fn each_recorded_run_gives_the_same_files_calls_and_lines() {
    for run in runs(include_str!("../testdata/worker.json")) {
        run.replay(tiles::FACT, as_now, |worker, video, place| {
            let calls = place.scratch.join("calls");
            let script = format!(
                "echo \"$*\" >> '{}'\nfor last; do :; done\n\
                 out=$(dirname \"$last\" | sed 's/%%/%/g')\n{}",
                calls.display(),
                run.tool
            );
            let tools = Tools {
                ffmpeg: place.script("ffmpeg", &script),
                devices: place.devices.clone(),
            };

            tiles::tile(worker, video, &tools);

            let called = fs::read_to_string(&calls).unwrap_or_default();
            let called = called.lines().map(|line| place.hide(line));
            let called: Vec<_> = called.map(without_number).collect();
            assert_eq!(called, run.calls, "{}: the calls", run.name);
        });
    }
}
