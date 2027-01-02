// The worker on the libraries of recorded runs, with passes that load no
// model in the place of the real ones.

use std::cell::RefCell;
use std::fs;
use std::path::Path;

use appearances::detect::{Settings, record_path};
use appearances::runtime::Error;
use appearances::summary::Summary;
use appearances::worker::{self, FACT, Passes};
use work::pass::Pass;
use work::recorded::{Run, runs};

struct StandIn<'a> {
    run: &'a Run,
    calls: RefCell<Vec<String>>,
}

impl Passes for StandIn<'_> {
    fn detect(&self, video: &Path, settings: &Settings, pass: &Pass) -> Result<(), Error> {
        pass.limit.check()?;
        let mut call = format!(
            "detect --device {} --decode-threads {}",
            settings.device, settings.decode_threads
        );
        if let Some(decoder) = &settings.hwaccel {
            call += &format!(" --hwaccel {decoder}");
        }
        if let Some(cache) = &settings.cache {
            call += &format!(" --cache {}", cache.display());
        }
        self.calls
            .borrow_mut()
            .push(format!("{call} {}", video.display()));
        let refused = !self.run.tool.is_empty() && settings.hwaccel.is_some();
        if refused || self.run.detect.is_empty() {
            return Err("ffmpeg exited with exit status: 1".into());
        }
        let record = record_path(video);
        pass.volume.make_directory(record.parent().unwrap())?;
        pass.volume.write(&record, self.run.detect.as_bytes())?;
        Ok(())
    }

    fn matched(&self, folder: &Path, credits: &Path, pass: &Pass) -> Result<Summary, Error> {
        pass.limit.check()?;
        self.calls.borrow_mut().push(format!(
            "match --device cpu --credits {} {}",
            credits.display(),
            folder.display()
        ));
        if self.run.matched.is_empty() {
            return Err("no .contributors/ folder at or above the title".into());
        }
        Ok(serde_json::from_str(&self.run.matched)?)
    }
}

// The words that a recorded line and a line of the program have in common.
// The recorded runs started the passes as another program, whose end is in
// the log. The errors of a JSON reader and of a stop read in another way.
fn as_now(line: &str) -> String {
    let line = line
        .replace("appearances detect: exit status 1: appearances: ", "")
        .replace("appearances match: exit status 1: appearances: ", "")
        .replace(
            "appearances detect: context canceled: ",
            "the container was told to stop",
        );
    match line.find("reading a sample of ") {
        Some(at) => line[..at].into(),
        None => line,
    }
}

#[test]
fn each_recorded_run_gives_the_same_files_calls_and_lines() {
    for run in runs(include_str!("../testdata/worker.json")) {
        run.replay(FACT, as_now, |work, video, place| {
            for (name, text) in [
                ("face_detection_yunet_2023mar", "detector"),
                ("face_recognition_sface_2021dec", "embedder"),
            ] {
                fs::write(place.scratch.join(format!("{name}.onnx")), text).unwrap();
            }
            let passes = StandIn {
                run: &run,
                calls: RefCell::default(),
            };

            worker::work(work, video, &passes, &place.scratch, &place.devices);

            let calls = passes.calls.borrow();
            let calls: Vec<_> = calls.iter().map(|call| place.hide(call)).collect();
            assert_eq!(calls, run.calls, "{}: the calls", run.name);
        });
    }
}
