//! Recorded runs of a worker: the files of a library before a run, and after it the files, the
//! calls of the tool, the rescans, and the log. The files in `testdata/` of each program hold
//! them, and its tests run the program on the same library and compare.

use std::cell::RefCell;
use std::collections::BTreeMap;
use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::{Path, PathBuf};
use std::rc::Rc;
use std::time::{Duration, SystemTime};

use container::clock::Clock;
use container::ending::Ending;
use container::log::Log;
use serde::Deserialize;
use volume::Volume;
use volume::names::Kind;

use crate::item::Item;
use crate::job::{Library, Pod, stamp};
use crate::limit::Limit;
use crate::pass::Pass;
use crate::words::Words;
use crate::worker::{Video, Worker};

/// The second that the gap of every run counts from.
const SINCE: i64 = 1_700_005_000;

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Run {
    pub name: String,
    kind: String,
    video: String,
    size: i64,
    listed: bool,
    #[serde(default)]
    render_node: bool,
    #[serde(default)]
    last_try: bool,
    #[serde(default)]
    stopped: bool,
    /// What the stand-in of the tool does.
    pub tool: String,
    #[serde(default)]
    pub detect: String,
    #[serde(default, rename = "match")]
    pub matched: String,
    before: Vec<File>,
    after: Vec<File>,
    pub calls: Vec<String>,
    rescans: Vec<String>,
    log: Vec<String>,
}

#[derive(Debug, Deserialize)]
pub struct File {
    pub path: String,
    pub text: String,
    /// The second of the last change, where the run depends on it.
    #[serde(default)]
    pub modified: u64,
}

/// The library and the devices of one run.
pub struct Place {
    pub root: PathBuf,
    pub devices: PathBuf,
    /// A folder outside the library, for a stand-in and for what it writes.
    pub scratch: PathBuf,
    now: SystemTime,
    _folder: tempfile::TempDir,
}

/// Reads the recorded runs of one file.
pub fn runs(json: &str) -> Vec<Run> {
    serde_json::from_str(json).expect("the recorded runs are JSON")
}

/// Gives a pass that nothing ends, for a test of a part of a tool.
pub fn with_pass<T>(work: impl FnOnce(&Pass) -> T) -> T {
    let (ending, _end_now) = Ending::by_hand().unwrap();
    work(&Pass {
        volume: &Volume::new("test"),
        host: "a1",
        limit: &Limit::until_the_end(&ending),
        words: &Words::kept(),
    })
}

impl Run {
    /// Runs the worker on the library of this run, and compares everything that it left. `as_now`
    /// gives the words that a recorded line and a line of the program have in common, in the log
    /// and in the files.
    pub fn replay(
        &self,
        fact: &'static str,
        as_now: impl Fn(&str) -> String,
        work: impl FnOnce(&Worker, &Video, &Place),
    ) {
        let place = Place::new(&self.before);
        if self.render_node {
            fs::write(place.devices.join("renderD128"), "").unwrap();
        }
        let (ending, end_now) = Ending::by_hand().unwrap();
        // The end comes now for a run that was stopped, and with the function for another.
        let end_now = (!self.stopped).then_some(end_now);
        let (log, lines) = Log::in_memory();
        let rescans = Rc::new(RefCell::new(Vec::new()));
        let asked = Rc::clone(&rescans);
        let worker = Worker::new(
            self.pod(fact, &place.root),
            &log,
            &ending,
            &Clock::by_hand(place.now),
            "a1",
            move |folder| {
                asked.borrow_mut().push(folder.to_string());
                Ok(())
            },
        );
        let item = self.listed.then(|| Item {
            path: self.video.clone(),
            size: self.size,
            duration_ms: 1_050_000,
        });

        worker.visit(item, |worker, video| work(worker, video, &place));

        drop(end_now);
        let name = &self.name;
        let in_common = |files: BTreeMap<String, String>| -> BTreeMap<String, Vec<String>> {
            let lines = |text: String| text.lines().map(&as_now).collect();
            files
                .into_iter()
                .map(|(path, text)| (path, lines(text)))
                .collect()
        };
        assert_eq!(
            in_common(place.files()),
            in_common(files(&place, &self.after)),
            "{name}: the files"
        );
        assert_eq!(*rescans.borrow(), self.rescans, "{name}: the rescans");
        let expected: Vec<_> = self.log.iter().map(|line| as_now(line)).collect();
        let said: Vec<_> = lines
            .take()
            .iter()
            .map(|line| as_now(&place.hide(line)))
            .collect();
        assert_eq!(said, expected, "{name}: the log");
    }

    fn pod(&self, fact: &'static str, root: &Path) -> Pod {
        Pod {
            library: Library {
                namespace: "house".into(),
                name: "movies".into(),
                kind: Kind::named(&self.kind).unwrap(),
                root: root.into(),
                job: format!("movies-{fact}-1"),
                broker: String::new(),
                topics: "liken/library".into(),
            },
            fact,
            list: "movies-walk-1".into(),
            index: 0,
            webhook: "http://operator".into(),
            since: SINCE,
            last_try: self.last_try,
        }
    }
}

impl Place {
    /// Makes a library with these files. A path that ends with a slash is a folder.
    pub fn new(before: &[File]) -> Self {
        let folder = tempfile::tempdir().unwrap();
        let of = |name: &str| {
            let path = folder.path().join(name);
            fs::create_dir(&path).unwrap();
            path
        };
        let place = Place {
            root: of("library"),
            devices: of("dri"),
            scratch: of("scratch"),
            now: SystemTime::UNIX_EPOCH + Duration::from_secs(1_798_900_000),
            _folder: folder,
        };
        for file in before.iter().filter(|file| !file.path.ends_with('/')) {
            let path = place.root.join(&file.path);
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(&path, &file.text).unwrap();
        }
        // A write changes the time of its folder, so the times come after every file.
        for file in before.iter().filter(|file| file.modified != 0) {
            let at = SystemTime::UNIX_EPOCH + Duration::from_secs(file.modified);
            let path = fs::File::open(place.root.join(&file.path)).unwrap();
            path.set_modified(at).unwrap();
        }
        place
    }

    /// Writes a shell script into the scratch folder, and returns its path.
    pub fn script(&self, name: &str, text: &str) -> PathBuf {
        let path = self.scratch.join(name);
        fs::write(&path, format!("#!/bin/sh\n{text}\n")).unwrap();
        fs::set_permissions(&path, fs::Permissions::from_mode(0o755)).unwrap();
        path
    }

    /// A text with the folders of this place as the recorded runs write them.
    pub fn hide(&self, text: &str) -> String {
        text.replace(&*self.root.to_string_lossy(), "{root}")
            .replace(&*self.devices.to_string_lossy(), "{devices}")
    }

    /// Each file of the library with its text, and each empty folder.
    pub fn files(&self) -> BTreeMap<String, String> {
        let mut found = BTreeMap::new();
        let mut folders = vec![self.root.clone()];
        while let Some(folder) = folders.pop() {
            let mut entries = fs::read_dir(&folder).unwrap().peekable();
            if entries.peek().is_none() && folder != self.root {
                found.insert(format!("{}/", self.relative(&folder)), String::new());
            }
            for entry in entries {
                let path = entry.unwrap().path();
                if path.is_dir() {
                    folders.push(path);
                } else {
                    let text = fs::read_to_string(&path).unwrap();
                    found.insert(self.relative(&path), self.hide(&text));
                }
            }
        }
        found
    }

    fn relative(&self, path: &Path) -> String {
        let path = path.strip_prefix(&self.root).unwrap();
        path.to_string_lossy().into_owned()
    }
}

/// The recorded files, with the time of this run in place of `{now}`.
pub fn files(place: &Place, recorded: &[File]) -> BTreeMap<String, String> {
    let now = stamp(place.now).to_string();
    recorded
        .iter()
        .map(|file| (file.path.clone(), file.text.replace("{now}", &now)))
        .collect()
}
