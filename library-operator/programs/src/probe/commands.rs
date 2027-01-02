//! The reads of a media file, with ffprobe and ffmpeg.

use std::ffi::OsString;
use std::io::{self, BufReader, Read};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdout, Command, Stdio};
use std::thread;
use std::time::Duration;

use work::command::{Killed, ended, output};
use work::limit::{Cut, Limit};

use crate::subtitles::pictures::packets::{self, Packet};

/// The time for one read. A file that the kernel can't read then costs a minute, and the next one
/// has its turn.
pub const LONGEST: Duration = Duration::from_secs(60);

/// How long a window of subtitle packets is, in seconds.
const WINDOW: u32 = 300;

/// The luma above which a row counts as a picture: 24 of 255, which is FFmpeg's default. As a share
/// it is right for 10 bits as well, whose black is at 64.
const DARKEST: &str = "0.094";

/// The programs that read a file.
pub struct Tools {
    pub ffprobe: PathBuf,
    pub ffmpeg: PathBuf,
}

impl Default for Tools {
    fn default() -> Self {
        Self {
            ffprobe: "ffprobe".into(),
            ffmpeg: "ffmpeg".into(),
        }
    }
}

impl Tools {
    /// The streams, the chapters, and the format of a file, as JSON.
    pub fn header(&self, path: &Path, limit: &Limit) -> Result<Vec<u8>, String> {
        let options = "-v error -print_format json -show_format -show_streams -show_chapters";
        run(&self.ffprobe, &arguments(options, path), limit)
    }

    /// What cropdetect says about one frame of a stream, at a second of the file.
    pub fn sample(
        &self,
        path: &Path,
        stream: usize,
        at: f64,
        limit: &Limit,
    ) -> Result<String, String> {
        let output = run(&self.ffmpeg, &sample_arguments(path, stream, at), limit)?;
        Ok(String::from_utf8_lossy(&output).into_owned())
    }

    /// Gives the packets of the subtitle streams in one window to `each`, until that returns false.
    ///
    /// ffprobe stops at the first subtitle after the window. Where nobody speaks for long, that is
    /// minutes of the file away. So the end of the time is no error, and the packets until then count.
    pub fn window(
        &self,
        path: &Path,
        start: f64,
        limit: &Limit,
        each: &mut dyn FnMut(Packet) -> bool,
    ) -> Result<(), String> {
        limit.check().map_err(|cut| cut.to_string())?;
        let mut command = Command::new(&self.ffprobe);
        command
            .args(window_arguments(path, start))
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        let mut child = Killed(
            command
                .spawn()
                .map_err(|error| format!("ffprobe: {error}"))?,
        );
        let words = words_of(&mut child.0);
        let Some(answer) = child.0.stdout.take() else {
            return Err("ffprobe has no output".to_owned());
        };
        let mut answer = BufReader::with_capacity(1 << 16, Waited { answer, limit });

        let read = packets::read(&mut answer, each);
        if let Ok(true) = read {
            return Ok(());
        }
        if read.is_ok() {
            // ffprobe ends when it has written the rest.
            let _ = io::copy(&mut answer, &mut io::sink());
        }
        match limit.check() {
            Err(Cut::Stopped) => return Err(Cut::Stopped.to_string()),
            Err(Cut::TookTooLong(_)) => return Ok(()),
            Ok(()) => {}
        }
        if read.is_err() {
            let _ = child.0.kill();
        }
        let status = child
            .0
            .wait()
            .map_err(|error| format!("ffprobe: {error}"))?;
        let words = words.join().unwrap_or_default();
        match read {
            // An answer that ffprobe cut short can't be read either, and its own words say why.
            Err(error) if words.is_empty() => {
                Err(format!("reading the packets that ffprobe wrote: {error}"))
            }
            _ if !status.success() => Err(format!("ffprobe: {}{words}", ended(status))),
            Err(error) => Err(format!(
                "reading the packets that ffprobe wrote: {error}{words}"
            )),
            Ok(_) => Ok(()),
        }
    }
}

/// The output of a command that waits for each part of it no longer than the limit.
struct Waited<'a> {
    answer: ChildStdout,
    limit: &'a Limit,
}

impl Read for Waited<'_> {
    fn read(&mut self, into: &mut [u8]) -> io::Result<usize> {
        self.limit.ready(&self.answer).map_err(io::Error::other)?;
        self.answer.read(into)
    }
}

/// Reads what a command writes to its standard error, so that it never waits for a full pipe.
fn words_of(child: &mut Child) -> thread::JoinHandle<String> {
    let errors = child.stderr.take();
    thread::spawn(move || {
        let mut words = Vec::new();
        if let Some(mut errors) = errors {
            let _ = errors.read_to_end(&mut words);
        }
        suffix(&String::from_utf8_lossy(&words))
    })
}

/// The words of a command, for the end of its error.
fn suffix(words: &str) -> String {
    match words.trim() {
        "" => String::new(),
        words => format!(": {words}"),
    }
}

fn run(program: &Path, arguments: &[OsString], limit: &Limit) -> Result<Vec<u8>, String> {
    let name = program.file_name().unwrap_or_default().to_string_lossy();
    let output = output(Command::new(program).args(arguments), limit)
        .map_err(|failed| format!("{name}: {failed}"))?;
    if output.status.success() {
        return Ok(output.stdout);
    }
    Err(format!(
        "{name}: {}{}",
        ended(output.status),
        suffix(&output.stderr)
    ))
}

fn arguments(options: &str, path: &Path) -> Vec<OsString> {
    options
        .split(' ')
        .map(OsString::from)
        .chain([path.into()])
        .collect()
}

fn window_arguments(path: &Path, start: f64) -> Vec<OsString> {
    let options = format!(
        "-v error -print_format json=c=1 -select_streams s -read_intervals {start}%+{WINDOW} -show_packets -show_data \
         -show_entries packet=stream_index,pts_time,data"
    );
    arguments(&options, path)
}

/// `-ss` before `-i` finds the place with the index of the file, and `-noaccurate_seek` takes the key
/// frame before it, so ffmpeg decodes one frame. With one thread for the decoder and one for the
/// filter, its memory doesn't grow with the cores of the node.
fn sample_arguments(path: &Path, stream: usize, at: f64) -> Vec<OsString> {
    let before =
        format!("-nostdin -v error -threads 1 -filter_threads 1 -noaccurate_seek -ss {at:.3} -i");
    let after = format!(
        "-map 0:{stream} -frames:v 1 -vf cropdetect=limit={DARKEST}:skip=0,metadata=mode=print:file=- -f null -"
    );
    let mut all = arguments(&before, path);
    all.extend(after.split(' ').map(OsString::from));
    all
}

#[cfg(test)]
impl Tools {
    /// Both programs as shell scripts in a directory.
    pub fn scripts(directory: &Path, ffprobe: &str, ffmpeg: &str) -> Self {
        use std::os::unix::fs::PermissionsExt;

        let script = |name: &str, lines: &str| {
            let path = directory.join(name);
            std::fs::write(&path, format!("#!/bin/sh\n{lines}\n")).unwrap();
            std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o755)).unwrap();
            path
        };
        Self {
            ffprobe: script("ffprobe", ffprobe),
            ffmpeg: script("ffmpeg", ffmpeg),
        }
    }
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::ending::Ending;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Case {
        at: f64,
        window: Vec<String>,
        sample: Vec<String>,
    }

    fn text(arguments: &[OsString]) -> Vec<String> {
        arguments
            .iter()
            .map(|argument| argument.to_string_lossy().into_owned())
            .collect()
    }

    #[test]
    fn the_arguments_are_the_recorded_ones() {
        recorded::each("probe/arguments.jsonl", |case: Case| {
            let film = Path::new("film.mkv");
            assert_eq!(text(&window_arguments(film, case.at)), case.window);
            assert_eq!(text(&sample_arguments(film, 2, case.at)), case.sample);
        });
    }

    /// What a window gives with this script as ffprobe: the number of packets, and the error.
    fn window(script: &str, limit: Duration, most: usize) -> (usize, Result<(), String>) {
        let directory = tempfile::tempdir().unwrap();
        let (ending, _end) = Ending::by_hand().unwrap();
        let mut packets = 0;
        let read = Tools::scripts(directory.path(), script, "").window(
            Path::new("film.mkv"),
            0.0,
            &Limit::of(&ending, limit),
            &mut |_| {
                packets += 1;
                packets < most
            },
        );
        (packets, read)
    }

    const ONE: &str = r#"{"stream_index":2,"pts_time":"1.5","data":""}"#;

    #[test]
    fn a_window_gives_every_packet() {
        let script = format!("echo '{{\"packets\":[{ONE},{ONE}]}}'");

        assert_eq!(window(&script, LONGEST, 9), (2, Ok(())));
    }

    #[test]
    fn a_window_ends_when_it_has_enough() {
        let script = format!("echo '{{\"packets\":[{ONE},{ONE},'; exec sleep 60");

        assert_eq!(window(&script, LONGEST, 1), (1, Ok(())));
    }

    #[test]
    fn the_packets_until_the_limit_count() {
        let script = format!("echo '{{\"packets\":[{ONE},'; exec sleep 60");

        assert_eq!(window(&script, Duration::from_millis(300), 9), (1, Ok(())));
    }

    #[test]
    fn a_window_that_fails_has_the_words_of_ffprobe() {
        let cut = format!(
            "echo '{{\"packets\":[{ONE},'; echo 'film.mkv: no data' >&2; sleep 0.2; exit 1"
        );
        let (packets, failed) = window(&cut, LONGEST, 9);

        assert_eq!(packets, 1);
        assert!(failed.unwrap_err().ends_with(": film.mkv: no data"));

        let whole = "echo '{\"packets\":[]}'; echo 'film.mkv: no data' >&2; exit 1";
        assert_eq!(
            window(whole, LONGEST, 9),
            (
                0,
                Err("ffprobe: exit status 1: film.mkv: no data".to_owned())
            )
        );
        assert!(
            window("echo '{\"packets\":3}'", LONGEST, 9)
                .1
                .unwrap_err()
                .starts_with("reading the packets")
        );
        assert_eq!(window("", LONGEST, 9), (0, Ok(())));
    }

    #[test]
    fn the_end_of_the_container_ends_a_window() {
        let directory = tempfile::tempdir().unwrap();
        let (ending, end) = Ending::by_hand().unwrap();
        let limit = Limit::of(&ending, LONGEST);
        let tools = Tools::scripts(
            directory.path(),
            &format!("echo '{{\"packets\":[{ONE},'; exec sleep 60"),
            "",
        );
        let mut end = Some(end);

        let read = tools.window(Path::new("film.mkv"), 0.0, &limit, &mut |_| {
            drop(end.take());
            true
        });

        assert_eq!(read, Err("the container was told to stop".to_owned()));
    }

    #[test]
    fn a_header_that_fails_has_the_words_of_ffprobe() {
        let directory = tempfile::tempdir().unwrap();
        let (ending, _end) = Ending::by_hand().unwrap();
        let limit = Limit::of(&ending, LONGEST);
        let tools = Tools::scripts(
            directory.path(),
            "echo 'no such file' >&2; exit 1",
            "echo \"$@\"",
        );

        let failed = tools.header(Path::new("film.mkv"), &limit).unwrap_err();
        assert_eq!(failed, "ffprobe: exit status 1: no such file");
        assert!(
            tools
                .sample(Path::new("film.mkv"), 1, 2.0, &limit)
                .unwrap()
                .contains("-map 0:1")
        );
    }
}
