//! The command line. The pod passes no flags. They are for a workstation
//! and for the tests.

#[cfg(feature = "capture")]
use std::path::PathBuf;
use std::time::Duration;

#[cfg(feature = "capture")]
use super::fault::Fault;
use crate::stream;

/// How many seconds the program waits for a window before it exits, for the
/// supervisor to start it again. Unset or not positive, it waits forever and
/// has no supervisor, as on a workstation. The idle screen of
/// `media-operator` reads the same variable.
pub const WINDOW_GRACE: &str = "IDLE_WINDOW_GRACE_SECONDS";

/// The text printed for `--help`.
#[cfg(feature = "capture")]
pub const HELP: &str = concat!(
    "studio-screen [FLAGS]\n\n",
    "Shows whether a studio is being recorded.\n\n",
    "  --url URL                where the lines come from; the default is\n",
    "                           http://127.0.0.1:8081/screen\n",
    "  --size WxH               the window size to request; the default is 1920x1080\n",
    "  --quit-after SECONDS     when to exit\n",
    "  --capture DIR            where captured PNGs go\n",
    "  --capture-at \"0.5,3.2\"   one PNG of the rendered frame at each second listed;\n",
    "                           the run ends after the last one\n",
    "  --fault lost:SECONDS     lose the GPU device at that second, or with\n",
    "                           hung:SECONDS stop the frame loop, for a test\n",
    "  --help                   print this and exit\n",
);
#[cfg(not(feature = "capture"))]
pub const HELP: &str = concat!(
    "studio-screen [FLAGS]\n\n",
    "Shows whether a studio is being recorded.\n\n",
    "  --url URL                where the lines come from; the default is\n",
    "                           http://127.0.0.1:8081/screen\n",
    "  --size WxH               the window size to request; the default is 1920x1080\n",
    "  --quit-after SECONDS     when to exit\n",
    "  --help                   print this and exit\n",
);

#[derive(Debug, PartialEq)]
pub enum Invocation {
    Run(Options),
    Help,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Options {
    pub url: String,
    pub size: (u32, u32),
    pub quit_after: Option<f64>,
    #[cfg(feature = "capture")]
    pub capture_dir: Option<PathBuf>,
    #[cfg(feature = "capture")]
    pub capture_at: Vec<f64>,
    #[cfg(feature = "capture")]
    pub fault: Option<Fault>,
    /// From [`WINDOW_GRACE`]. `None` turns the watchdog off.
    pub window_grace: Option<Duration>,
}

impl Default for Options {
    fn default() -> Self {
        Self {
            url: stream::ADDRESS.into(),
            size: (1920, 1080),
            quit_after: None,
            #[cfg(feature = "capture")]
            capture_dir: None,
            #[cfg(feature = "capture")]
            capture_at: Vec::new(),
            #[cfg(feature = "capture")]
            fault: None,
            window_grace: None,
        }
    }
}

impl Options {
    /// Reads the flags, and the grace period from the environment.
    pub fn from_process() -> Result<Invocation, String> {
        let grace = std::env::var(WINDOW_GRACE).unwrap_or_default();
        Self::parse(std::env::args().skip(1), &grace)
    }

    /// `--help` wins as soon as it is read, and the arguments after it
    /// aren't checked.
    pub fn parse(
        args: impl IntoIterator<Item = String>,
        window_grace: &str,
    ) -> Result<Invocation, String> {
        let mut options = Options {
            window_grace: grace(window_grace),
            ..Options::default()
        };
        let mut args = args.into_iter();
        while let Some(arg) = args.next() {
            let mut value = || args.next().ok_or_else(|| format!("{arg} needs a value"));
            match arg.as_str() {
                "--help" => return Ok(Invocation::Help),
                "--url" => options.url = value()?,
                "--size" => options.size = size(&value()?)?,
                "--quit-after" => options.quit_after = Some(seconds(&value()?)?),
                #[cfg(feature = "capture")]
                "--capture" => options.capture_dir = Some(value()?.into()),
                #[cfg(feature = "capture")]
                "--capture-at" => {
                    options.capture_at =
                        value()?.split(',').map(seconds).collect::<Result<_, _>>()?;
                    options.capture_at.sort_by(f64::total_cmp);
                }
                #[cfg(feature = "capture")]
                "--fault" => options.fault = Some(Fault::parse(&value()?)?),
                other => {
                    return Err(format!(
                        "unknown flag {other}, run with --help to list the flags"
                    ));
                }
            }
        }
        Ok(Invocation::Run(options))
    }
}

fn grace(text: &str) -> Option<Duration> {
    let seconds: f64 = text.trim().parse().ok()?;
    (seconds > 0.0 && seconds.is_finite()).then(|| Duration::from_secs_f64(seconds))
}

fn seconds(text: &str) -> Result<f64, String> {
    text.trim()
        .parse()
        .map_err(|_| format!("{text:?} is not a number of seconds"))
}

fn size(text: &str) -> Result<(u32, u32), String> {
    text.split_once('x')
        .and_then(|(width, height)| Some((width.parse().ok()?, height.parse().ok()?)))
        .ok_or_else(|| format!("size {text:?} is not WIDTHxHEIGHT"))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn parse(line: &str) -> Result<Invocation, String> {
        Options::parse(line.split_whitespace().map(String::from), "")
    }

    #[test]
    fn no_flags_reads_the_stream_of_the_pod() {
        assert_eq!(parse(""), Ok(Invocation::Run(Options::default())));
        assert_eq!(Options::default().url, "http://127.0.0.1:8081/screen");
    }

    #[test]
    fn each_flag_sets_its_option() {
        assert_eq!(
            parse("--url http://127.0.0.1:9/screen --size 1280x400 --quit-after 3"),
            Ok(Invocation::Run(Options {
                url: "http://127.0.0.1:9/screen".into(),
                size: (1280, 400),
                quit_after: Some(3.0),
                ..Options::default()
            }))
        );
    }

    #[cfg(feature = "capture")]
    #[test]
    fn the_capture_flags_set_their_options() {
        assert_eq!(
            parse("--capture /frames --capture-at 3.2,0.5"),
            Ok(Invocation::Run(Options {
                capture_dir: Some("/frames".into()),
                capture_at: vec![0.5, 3.2],
                ..Options::default()
            }))
        );
    }

    #[test]
    fn help_ends_the_parse() {
        assert_eq!(parse("--size 800x600 --help --what"), Ok(Invocation::Help));
    }

    #[test]
    fn the_help_has_every_flag_and_the_default_address() {
        for flag in ["--url", "--size", "--quit-after", "--help"] {
            assert!(HELP.contains(&format!("\n  {flag} ")), "{flag}");
        }
        assert!(HELP.contains(stream::ADDRESS));
    }

    #[test]
    fn a_bad_command_line_names_what_is_wrong() {
        let cases = [
            (
                "--wallpaper",
                "unknown flag --wallpaper, run with --help to list the flags",
            ),
            ("--size", "--size needs a value"),
            ("--size 1920", "size \"1920\" is not WIDTHxHEIGHT"),
            ("--quit-after soon", "\"soon\" is not a number of seconds"),
        ];
        for (line, error) in cases {
            assert_eq!(parse(line), Err(error.into()));
        }
    }

    #[test]
    fn the_window_grace_is_a_positive_number_of_seconds() {
        assert_eq!(grace("15"), Some(Duration::from_secs(15)));
        for off in ["", "0", "-1", "inf", "soon"] {
            assert_eq!(grace(off), None, "{off:?}");
        }
    }
}
