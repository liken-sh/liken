//! What a pod learns from its environment.

use std::path::PathBuf;
use std::time::{Duration, SystemTime};

use container::environment::Environment;
use container::opaque::LIBRARY_MOUNT;
use volume::Time;
use volume::names::Kind;

/// How many times the Job runs a pod again for one index.
const RETRIES: i64 = 2;

/// The first part of each topic, when the operator names no other.
const TOPIC_BASE: &str = "liken/library";

/// The Library that a program works for, its volume, and its bus.
#[derive(Clone, Debug)]
pub struct Library {
    pub namespace: String,
    pub name: String,
    pub kind: Kind,
    /// The Library's folder on the mounted volume.
    pub root: PathBuf,
    /// The name of the Job.
    pub job: String,
    /// The address of the broker, and the first part of each topic.
    pub broker: String,
    pub topics: String,
}

impl Library {
    pub fn of(environment: &Environment) -> Result<Self, String> {
        let kind = environment.text("LIBRARY_KIND");
        let root = environment.text("LIBRARY_ROOT").trim_matches('/');
        Ok(Library {
            namespace: environment.text("LIBRARY_NAMESPACE").into(),
            name: environment.text("LIBRARY_NAME").into(),
            kind: Kind::named(kind)
                .ok_or_else(|| format!("LIBRARY_KIND is {kind:?}, which is no kind of library"))?,
            root: match root {
                "" => LIBRARY_MOUNT.into(),
                root => PathBuf::from(LIBRARY_MOUNT).join(root),
            },
            job: environment.text("JOB_NAME").into(),
            broker: environment.text("LIBRARY_BUS_ADDRESS").into(),
            topics: match environment.text("LIBRARY_TOPIC_BASE") {
                "" => TOPIC_BASE.into(),
                base => base.into(),
            },
        })
    }

    /// The name that the temporary files of one container of the Job have.
    pub fn writer(&self, container: &str) -> String {
        match self.job.as_str() {
            "" => String::new(),
            job => format!("{job}-{container}"),
        }
    }
}

/// One pod of a worker Job.
#[derive(Clone, Debug)]
pub struct Pod {
    pub library: Library,
    /// The fact that it works on, such as `trickplay`.
    pub fact: &'static str,
    /// The library Job that listed the videos, and the place of this pod's video in the list.
    pub list: String,
    pub index: u32,
    /// Where the operator takes the request for a rescan. It is empty when it takes none.
    pub webhook: String,
    /// The second from which the gap counts. An attempt from then on may not be in the catalog.
    pub since: i64,
    /// Whether every retry of the index has failed, so that the Job runs no pod after this one.
    pub last_try: bool,
}

impl Pod {
    /// A pod without an index or a list is a manifest to repair, so it fails before it reads
    /// the volume.
    pub fn of(environment: &Environment, fact: &'static str) -> Result<Self, String> {
        let named = environment.text("LIBRARY_FACT");
        if named != fact {
            return Err(format!(
                "LIBRARY_FACT names {named:?}, and this program works on {fact}"
            ));
        }
        let index = environment.text("JOB_COMPLETION_INDEX");
        let list = environment.text("LIBRARY_WORK_LIST");
        if list.is_empty() {
            return Err("LIBRARY_WORK_LIST names no list".into());
        }
        // Without a time that can be read, every attempt counts as later than the gap. Without a
        // number of failures, which an older cluster doesn't give, the pod is a first try.
        let since = Time::parse(environment.text("LIBRARY_GAP_SINCE")).unwrap_or_default();
        let failures: i64 = environment
            .text("JOB_INDEX_FAILURES")
            .parse()
            .unwrap_or_default();
        Ok(Pod {
            library: Library::of(environment)?,
            fact,
            list: list.into(),
            index: index.parse().map_err(|_| {
                format!("JOB_COMPLETION_INDEX is {index:?}, which is not the index of an Indexed Job's pod")
            })?,
            webhook: environment.text("LIBRARY_WEBHOOK").into(),
            since: since.unix(),
            last_try: failures >= RETRIES,
        })
    }

    /// The name that this pod's temporary files have. The pods of a Job share its name, so each
    /// adds its index, and none renames the temporary of another in a folder that they share.
    pub fn writer(&self) -> String {
        format!("{}-{}", self.library.writer(self.fact), self.index)
    }
}

/// A length as Go writes a duration, to the second: `1h41m40s`.
pub fn length(time: Duration) -> String {
    let seconds = time.as_secs_f64().round() as u64;
    let (hours, minutes, seconds) = (seconds / 3600, seconds / 60 % 60, seconds % 60);
    match (hours, minutes) {
        (0, 0) => format!("{seconds}s"),
        (0, _) => format!("{minutes}m{seconds}s"),
        _ => format!("{hours}h{minutes}m{seconds}s"),
    }
}

/// A count with its noun: `1 face`, `3 faces`.
pub fn counted(count: usize, noun: &str) -> String {
    match count {
        1 => format!("1 {noun}"),
        _ => format!("{count} {noun}s"),
    }
}

/// A time of the clock as the ledger writes it.
pub fn stamp(now: SystemTime) -> Time {
    Time::from(now)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn environment(changed: &[(&str, &str)]) -> Environment {
        let mut all = vec![
            ("LIBRARY_FACT", "trickplay"),
            ("LIBRARY_KIND", "movies"),
            ("LIBRARY_ROOT", "films"),
            ("LIBRARY_NAMESPACE", "house"),
            ("LIBRARY_NAME", "movies"),
            ("LIBRARY_WEBHOOK", "http://operator/webhooks/house/movies"),
            ("LIBRARY_WORK_LIST", "movies-walk-1"),
            ("LIBRARY_GAP_SINCE", "2026-11-14T12:00:00.123456789Z"),
            ("LIBRARY_BUS_ADDRESS", "mqtt://broker:1883"),
            ("JOB_COMPLETION_INDEX", "7"),
            ("JOB_NAME", "movies-trickplay-1"),
        ];
        for (name, value) in changed {
            all.retain(|(held, _)| held != name);
            all.push((name, value));
        }
        // An Environment takes an array, so the names that no test sets are empty.
        let mut fixed = [("", ""); 16];
        fixed[..all.len()].copy_from_slice(&all);
        Environment::from(fixed)
    }

    #[test]
    fn a_pod_reads_its_environment() {
        let pod = Pod::of(&environment(&[]), "trickplay").unwrap();

        assert_eq!(pod.library.root, PathBuf::from("/library/films"));
        assert_eq!(pod.library.topics, "liken/library");
        assert_eq!(pod.writer(), "movies-trickplay-1-trickplay-7");
        assert_eq!((pod.index, pod.since), (7, 1_794_657_600));
        assert_eq!(pod.list, "movies-walk-1");
        assert!(!pod.last_try);
    }

    #[test]
    fn a_manifest_to_repair_is_an_error_that_names_the_variable() {
        for (name, value) in [
            ("LIBRARY_FACT", "probe"),
            ("JOB_COMPLETION_INDEX", ""),
            ("JOB_COMPLETION_INDEX", "-1"),
            ("JOB_COMPLETION_INDEX", "one"),
            ("LIBRARY_WORK_LIST", ""),
            ("LIBRARY_KIND", "songs"),
        ] {
            let error = Pod::of(&environment(&[(name, value)]), "trickplay").unwrap_err();

            assert!(error.starts_with(name), "{name}={value:?}: {error}");
        }
    }

    #[test]
    fn the_last_try_is_the_one_after_two_failures() {
        for (failures, last) in [
            ("", false),
            ("x", false),
            ("1", false),
            ("2", true),
            ("3", true),
        ] {
            let environment = environment(&[("JOB_INDEX_FAILURES", failures)]);

            let pod = Pod::of(&environment, "trickplay").unwrap();

            assert_eq!(pod.last_try, last, "{failures:?}");
        }
    }

    #[test]
    fn a_time_that_cannot_be_read_is_before_every_attempt() {
        let pod = Pod::of(&environment(&[("LIBRARY_GAP_SINCE", "noon")]), "trickplay").unwrap();

        assert!(pod.since < 0, "{}", pod.since);
    }

    #[test]
    fn a_library_at_the_top_of_the_volume_and_a_base_of_its_own() {
        let environment =
            environment(&[("LIBRARY_ROOT", ""), ("LIBRARY_TOPIC_BASE", "den/library")]);

        let library = Library::of(&environment).unwrap();

        assert_eq!(library.root, PathBuf::from("/library"));
        assert_eq!(library.topics, "den/library");
    }

    #[test]
    fn a_length_and_a_count_read_as_words() {
        for (seconds, text) in [
            (0.0, "0s"),
            (59.6, "1m0s"),
            (1050.0, "17m30s"),
            (7200.0, "2h0m0s"),
        ] {
            assert_eq!(length(Duration::from_secs_f64(seconds)), text);
        }
        assert_eq!(counted(1, "face"), "1 face");
        assert_eq!(counted(0, "face"), "0 faces");
    }
}
