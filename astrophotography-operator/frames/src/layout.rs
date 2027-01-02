//! Where a frame is in an outbox:
//!
//! ```text
//! <Camera>/<Reservation>/<Target>/<name>.fits
//! <Camera>/<Reservation>/_centering/<FRAMEID>.fits
//! ```
//!
//! The operator tells the camera's driver to write there, by the same layout in
//! its Go package `outbox`. Both read `outbox/testdata/paths.json` in their
//! tests. A light frame can be in directories under its target's.

/// The directory of a reservation's centering frames. The name of a target
/// can't have a `_`.
pub const CENTERING: &str = "_centering";

/// The end of each frame's name.
pub const EXTENSION: &str = ".fits";

/// Returns the target of the frame at a path, or nothing for a centering
/// frame. The error says why the path isn't one of a frame.
pub fn target(path: &str) -> Result<Option<&str>, String> {
    let Some(name) = path.strip_suffix(EXTENSION) else {
        return Err(format!("{path:?} is not a {EXTENSION} file"));
    };
    let parts: Vec<&str> = name.split('/').collect();
    if parts.len() < 4 {
        return Err(format!(
            "{path:?} is not inside a target's directory or the {CENTERING} directory"
        ));
    }
    if parts.iter().any(|part| matches!(*part, "" | "." | "..")) {
        return Err(format!("{path:?} has an empty, '.', or '..' path element"));
    }
    match parts[2] {
        CENTERING if parts.len() > 4 => Err(format!(
            "{path:?} is in a subdirectory of {CENTERING}, which holds only files"
        )),
        CENTERING => Ok(None),
        target => Ok(Some(target)),
    }
}

#[cfg(test)]
mod tests {
    use serde_json::Value;

    use super::*;

    #[test]
    fn a_path_has_the_target_that_the_operator_gave_it() {
        let text = include_str!("../../outbox/testdata/paths.json");
        let cases: Vec<Value> = serde_json::from_str(text).unwrap();
        for case in cases {
            let path = case["path"].as_str().unwrap();
            let want = match case["refused"].as_str() {
                Some(why) => Err(why.to_string()),
                None => Ok(case["target"].as_str()),
            };
            assert_eq!(target(path), want, "{path}");
        }
    }
}
