//! The video that a pod works on.

use std::time::Duration;

use serde::Deserialize;

use crate::job::Pod;

/// One video of the list, as the library Job published it.
#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct Item {
    /// The path of the video, relative to the root of the library.
    pub path: String,
    /// The size in bytes that the walk found. A file of another size is another video.
    pub size: i64,
    #[serde(rename = "durationMs")]
    pub duration_ms: i64,
}

impl Item {
    pub fn duration(&self) -> Duration {
        Duration::from_millis(self.duration_ms.try_into().unwrap_or_default())
    }

    /// Reads the payload of the message at an index.
    pub fn read(payload: &[u8], index: u32) -> Result<Self, String> {
        match serde_json::from_slice::<Item>(payload) {
            Ok(item) if !item.path.is_empty() => Ok(item),
            // The payload can hold a title, so the error gives only its length.
            _ => Err(format!(
                "the message at index {index} of the list, of {} bytes, is not a video",
                payload.len()
            )),
        }
    }
}

/// The topic of the video of one pod.
pub fn topic(pod: &Pod) -> String {
    let library = &pod.library;
    format!(
        "{}/libraries/{}/{}/missing/{}/{}/{}",
        library.topics, library.namespace, library.name, pod.fact, pod.list, pod.index
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_video_reads_from_the_payload_that_the_library_job_writes() {
        let payload = br#"{"path":"One (2001)/One (2001).mkv","size":5,"durationMs":1050000}"#;

        let item = Item::read(payload, 0).unwrap();

        assert_eq!(item.path, "One (2001)/One (2001).mkv");
        assert_eq!((item.size, item.duration()), (5, Duration::from_secs(1050)));
    }

    #[test]
    fn a_payload_that_is_no_video_is_an_error_without_its_text() {
        for payload in ["One (2001)", "{}", r#"{"path":"","size":1}"#, "3"] {
            let error = Item::read(payload.as_bytes(), 4).unwrap_err();

            assert!(error.contains("index 4"), "{error}");
            assert!(!error.contains("One"), "{error}");
        }
    }
}
