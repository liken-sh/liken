//! One file of a trailer, from its site to its place beside the title.

use std::fs::File as OnDisk;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use volume::ledger::TrailerFile;
use work::command;
use work::job::length;
use work::limit::Limit;

use super::answers::Provider;
use super::list::File;
use super::names;
use crate::catalog::fact::result;
use crate::catalog::titles::TrailerRow;
use crate::ending::Ending;
use crate::facts::{Title, Work, probe};
use crate::opaque::opaque_id;
use crate::probe::commands::Tools as Programs;

/// How long one file may take.
pub const PULL_TIME: Duration = Duration::from_secs(10 * 60);
const REMUX_TIME: Duration = Duration::from_secs(10 * 60);

/// A shorter file is a picture that stands still, and a longer one is a whole film. A TV spot has 15
/// seconds.
const SHORTEST: Duration = Duration::from_secs(10);
const LONGEST: Duration = Duration::from_secs(8 * 60);

/// The folder of the trailers of a title, which the walk and other players know.
const FOLDER: &str = "trailers";

/// The two steps that run another program.
pub struct Tools {
    /// Copies the streams of the first file into the second one.
    pub remux: fn(&Work, &Path, &Path) -> Result<(), String>,
    /// Says why a file is no trailer.
    pub check: fn(&Work, &Path) -> Result<(), String>,
}

pub const TOOLS: Tools = Tools {
    remux: |work, from, to| remux(&Programs::default(), &work.ending, from, to),
    check: |work, path| check(&Programs::default(), &work.ending, path),
};

/// A temporary file of a pull, which goes away with the value. The walk passes over its name.
struct Temporary<'a> {
    work: &'a Work,
    path: PathBuf,
}

impl Drop for Temporary<'_> {
    fn drop(&mut self) {
        if !self.path.exists() {
            return;
        }
        if let Err(error) = self.work.volume.remove_temporary(&self.path) {
            self.work.say(&format!(
                "could not clear {}: {error}",
                self.work.named(&self.path)
            ));
        }
    }
}

/// Pulls a file, and returns its entry for the ledger with the result of the attempt. A file that
/// is there already is never replaced, and has no entry.
pub fn pull(
    work: &Work,
    tools: &Tools,
    site: &Provider,
    title: &Title,
    row: &TrailerRow,
    file: &File,
) -> (Option<TrailerFile>, &'static str) {
    let id = opaque_id(&title.id);
    let folder = work.folder(&title.path);
    if folder == work.root {
        work.say(&format!(
            "{id} has no folder of its own, so this fact pulls no trailer for it"
        ));
        return (None, result::NOTHING);
    }
    let failed = |line: String| {
        work.say(&line);
        (None, result::ERROR)
    };
    let directory = folder.join(FOLDER);
    if let Err(error) = work.volume.make_directory(&directory) {
        return failed(format!(
            "could not make {}: {error}",
            work.named(&directory)
        ));
    }
    let name = format!("{}.mp4", names::of_the_file(&row.name));
    let target = directory.join(&name);
    let named = work.named(&target);
    let stands = || {
        work.say(&format!("a file already stands at {named}"));
        (None, result::FOUND)
    };
    match target.try_exists() {
        Ok(true) => return stands(),
        Ok(false) => {}
        Err(error) => return failed(format!("could not read {named}: {error}")),
    }

    let pulled = Temporary {
        work,
        path: work.volume.hidden_temporary(&directory, "pull"),
    };
    let mut remuxed = work
        .volume
        .hidden_temporary(&directory, "remux")
        .into_os_string();
    remuxed.push(".mp4");
    let remuxed = Temporary {
        work,
        path: remuxed.into(),
    };

    let size = match take(site, &file.address, &pulled.path) {
        Ok(size) => size,
        Err(error) => return failed(format!("could not pull {}: {error}", file.address)),
    };
    #[allow(clippy::cast_precision_loss)]
    work.count_in(
        "trailer_fetch_bytes",
        format!("site={}", row.site),
        size as f64,
    );
    if let Err(error) = (tools.remux)(work, &pulled.path, &remuxed.path) {
        return failed(format!("could not remux the trailer of {id}: {error}"));
    }
    if let Err(error) = (tools.check)(work, &remuxed.path) {
        return failed(format!("the trailer of {id} is no trailer: {error}"));
    }
    match work.volume.create_once_from(&remuxed.path, &target) {
        Err(error) => return failed(format!("could not write {named}: {error}")),
        Ok(false) => return stands(),
        Ok(true) => {}
    }
    work.say(&format!(
        "wrote {named}, {}p and {size} bytes, from {}",
        file.height, row.site
    ));
    let entry = TrailerFile {
        provider: row.provider.clone(),
        key: row.key.clone(),
        url: file.address.clone(),
        file: format!("{FOLDER}/{name}"),
        height: file.height,
        size: i64::try_from(size).unwrap_or(i64::MAX),
        at: work.now(),
    };
    (Some(entry), result::FOUND)
}

/// Writes the file of a site as it arrives.
fn take(site: &Provider, address: &str, to: &Path) -> Result<u64, String> {
    let mut file = OnDisk::create(to).map_err(|error| error.to_string())?;
    let size = site
        .pull(address, &mut file)
        .map_err(|failed| failed.to_string())?;
    file.sync_all().map_err(|error| error.to_string())?;
    Ok(size)
}

/// Copies the streams into an MP4 with its index at the front, so a player starts at once.
fn remux(programs: &Programs, ending: &Ending, from: &Path, to: &Path) -> Result<(), String> {
    let mut ffmpeg = Command::new(&programs.ffmpeg);
    ffmpeg
        .args(["-nostdin", "-loglevel", "error", "-i"])
        .arg(from);
    ffmpeg
        .args(["-c", "copy", "-movflags", "+faststart", "-y"])
        .arg(to);
    let output = command::output(&mut ffmpeg, &Limit::of(ending, REMUX_TIME))
        .map_err(|failed| format!("ffmpeg: {failed}"))?;
    if output.status.success() {
        return Ok(());
    }
    Err(format!(
        "ffmpeg: {}: {}",
        command::ended(output.status),
        output.stderr.trim()
    ))
}

/// Whether a file is a trailer: it has a picture, and the length of one.
fn check(programs: &Programs, ending: &Ending, path: &Path) -> Result<(), String> {
    let record = probe::read_file(programs, path, ending)?;
    if !record.streams.iter().any(|stream| stream.kind == "video") {
        return Err("the file holds no video stream".to_owned());
    }
    fits(record.duration)
}

fn fits(seconds: f64) -> Result<(), String> {
    let plays = Duration::try_from_secs_f64(seconds).unwrap_or_default();
    if (SHORTEST..=LONGEST).contains(&plays) {
        return Ok(());
    }
    Err(format!(
        "the file runs {}, outside {} to {}",
        length(plays),
        length(SHORTEST),
        length(LONGEST)
    ))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ffmpeg_copies_the_streams_and_says_why_it_cannot() {
        let directory = tempfile::tempdir().unwrap();
        let (ending, _end) = Ending::by_hand().unwrap();
        let [from, to] = ["pulled", "remuxed.mp4"].map(|name| directory.path().join(name));
        let run = |ffmpeg: &str| {
            let programs = Programs::scripts(directory.path(), "", ffmpeg);
            remux(&programs, &ending, &from, &to)
        };

        run("for last; do :; done; echo \"$@\" > \"$last\"").unwrap();
        assert_eq!(
            std::fs::read_to_string(&to).unwrap(),
            format!(
                "-nostdin -loglevel error -i {} -c copy -movflags +faststart -y {}\n",
                from.display(),
                to.display()
            )
        );
        let error = run("echo no such codec >&2; exit 3").unwrap_err();
        assert_eq!(error, "ffmpeg: exit status 3: no such codec");
    }

    #[test]
    fn a_trailer_has_a_picture() {
        let directory = tempfile::tempdir().unwrap();
        let (ending, _end) = Ending::by_hand().unwrap();
        let checked = |kind: &str| {
            let answer = format!(
                r#"{{"streams": [{{"index": 0, "codec_type": "{kind}"}}], "format": {{"duration": "90"}}}}"#
            );
            let programs = Programs::scripts(directory.path(), &format!("echo '{answer}'"), "");
            check(&programs, &ending, &directory.path().join("remuxed.mp4"))
        };

        assert_eq!(checked("video"), Ok(()));
        assert_eq!(
            checked("audio"),
            Err("the file holds no video stream".to_owned())
        );
    }

    #[test]
    fn a_trailer_has_ten_seconds_to_eight_minutes() {
        for seconds in [10.0, 15.2, 480.0] {
            assert_eq!(fits(seconds), Ok(()));
        }
        for (seconds, said) in [
            (9.9, "10s"),
            (0.0, "0s"),
            (-3.0, "0s"),
            (480.1, "8m0s"),
            (4427.4, "1h13m47s"),
            (f64::NAN, "0s"),
        ] {
            assert_eq!(
                fits(seconds),
                Err(format!("the file runs {said}, outside 10s to 8m0s"))
            );
        }
    }
}
