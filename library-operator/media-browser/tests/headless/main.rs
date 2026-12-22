// The harness flags, run against a real window under cage on the wlroots
// headless backend, the way local/media-browser --headless runs them. Under
// cargo-llvm-cov the binary is instrumented, so these runs count the frame
// loop and the graphics setup toward the coverage floor. The test fails when
// cage is missing; a skip would let a run pass under the floor.

mod broker;
mod cache;
mod faces;
mod flags;
mod ground;
mod old_picture;
mod picker;
mod progress;
mod screens;

use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

// The binary this test run built. Under coverage it is the instrumented one.
const BINARY: &str = env!("CARGO_BIN_EXE_media-browser");

// How long a run may take before the compositor counts as hung.
const CAP: Duration = Duration::from_secs(30);

// What one headless run left behind.
struct Run {
    exit: String,
    log: String,
    seconds: f64,
    // The user and system CPU time of the browser, in seconds, from the
    // shell's `times`.
    cpu: f64,
}

// A directory of this run's own, so one run never reads another's
// frames. The directory goes when the test ends, because the temp dir
// is tmpfs and every run's frames would otherwise stay in memory. A
// test that fails keeps its directory, so the frames are there to look
// at.
struct Workspace(PathBuf);

impl std::ops::Deref for Workspace {
    type Target = Path;

    fn deref(&self) -> &Path {
        &self.0
    }
}

impl Drop for Workspace {
    fn drop(&mut self) {
        if !std::thread::panicking() {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }
}

fn workspace(name: &str) -> Workspace {
    let dir = std::env::temp_dir().join(format!("media-browser-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).expect("the run needs a directory of its own");
    Workspace(dir)
}

fn bounded(program: &str) -> Command {
    let mut command = Command::new("timeout");
    command.args(["--kill-after=2", &CAP.as_secs().to_string(), program]);
    command
}

// Run the media browser under cage with these flags and wait for it to end.
fn headless(dir: &Path, flags: &[&str]) -> Run {
    headless_with(dir, &[], flags)
}

// The same run with variables set on the client alone. The app-id and the
// window grace arrive that way in a pod, so a test that reads them states
// them here and not on the command line.
fn headless_with(dir: &Path, environment: &[(&str, &str)], flags: &[&str]) -> Run {
    headless_beside(":", dir, environment, flags)
}

// The same run, beside a shell script that changes something about the
// compositor. In the script, `$BROWSER` is the browser's binary.
fn headless_beside(script: &str, dir: &Path, environment: &[(&str, &str)], flags: &[&str]) -> Run {
    let log_path = dir.join("log");
    let exit_path = dir.join("exit");
    let times_path = dir.join("times");
    let log_file = std::fs::File::create(&log_path).expect("create the log");

    // Cage sets WAYLAND_DISPLAY for its child. Set the mode there before
    // the browser opens its window or it can capture the initial 1280x720
    // output. The shell saves the browser's status because Cage returns
    // its own.
    let started = Instant::now();
    let status = bounded("cage")
        .args(["--", "sh", "-c"])
        // A shell of its own runs the browser, so `times` counts neither
        // wlr-randr nor the script.
        .arg(format!(
            r#"
            wlr-randr --output HEADLESS-1 --custom-mode 1920x1080 || exit 1
            ({script}) &
            exec sh -c '
                times_path=$1; shift
                env POD_NAMESPACE=house "$@"
                echo $? > "$0"
                times > "$times_path"
            ' "$0" "$@"
        "#
        ))
        .arg(&exit_path)
        .arg(&times_path)
        .args(
            environment
                .iter()
                .map(|(name, value)| format!("{name}={value}")),
        )
        .arg(BINARY)
        .args(flags)
        .env("BROWSER", BINARY)
        .env_remove("WAYLAND_DISPLAY")
        .env("WLR_BACKENDS", "headless")
        .env("WLR_LIBINPUT_NO_DEVICES", "1")
        .stdout(Stdio::from(log_file.try_clone().expect("share the log")))
        .stderr(Stdio::from(log_file))
        .status()
        .expect("cage runs the client on the headless backend");
    assert!(
        status.success(),
        "cage ended with {status}\n{}",
        read(&log_path)
    );

    Run {
        exit: read(&exit_path).trim().to_string(),
        seconds: started.elapsed().as_secs_f64(),
        log: read(&log_path),
        cpu: children_cpu(&read(&times_path)),
    }
}

// The second line of the shell's `times` is the time of its children, such
// as `0m0.12s 0m0.05s`.
fn children_cpu(times: &str) -> f64 {
    times
        .lines()
        .nth(1)
        .unwrap_or_default()
        .split_whitespace()
        .filter_map(|field| field.strip_suffix('s')?.split_once('m'))
        .map(|(minutes, seconds)| {
            minutes.parse::<f64>().unwrap_or(f64::NAN) * 60.0
                + seconds.parse::<f64>().unwrap_or(f64::NAN)
        })
        .sum()
}

// One captured frame carries a drawing. The elements are light on a
// black ground, so a frame of one colour, and a frame no brighter than
// that ground, are both a client that opened a window and drew nothing
// into it. The size alone proves neither.
fn drawn(frame: &Path, run: &Run) {
    let pixels = image::open(frame)
        .unwrap_or_else(|error| panic!("{}: {error}\n{}", frame.display(), run.log))
        .to_rgb8();

    let ground = *pixels.get_pixel(0, 0);
    assert!(
        pixels.pixels().any(|pixel| *pixel != ground),
        "{} is one colour, {ground:?}\n{}",
        frame.display(),
        run.log
    );

    let brightest = pixels
        .pixels()
        .flat_map(|pixel| pixel.0)
        .max()
        .expect("the frame has pixels");
    assert!(
        brightest > 64,
        "{} reaches {brightest} of 255, no brighter than its ground\n{}",
        frame.display(),
        run.log
    );
}

// The seconds a run took after its first frame. The script and --quit-after
// both count from the first frame, so a timing assertion measures the
// timeline it scripted and not the time the runner's software renderer needs
// to draw that frame, which varies with the runner. A run that drew nothing
// reports no startup and keeps the whole wall clock.
fn after_the_first_frame(run: &Run, stats: &Path) -> f64 {
    let measured = measurements(stats, run);
    run.seconds - measured["seconds_to_first_frame"].as_f64().unwrap_or(0.0)
}

// The measurements the run wrote, parsed.
fn measurements(path: &Path, run: &Run) -> serde_json::Value {
    let text = std::fs::read_to_string(path)
        .unwrap_or_else(|error| panic!("{}: {error}\n{}", path.display(), run.log));
    serde_json::from_str(&text).unwrap_or_else(|error| panic!("{}: {error}", path.display()))
}

fn read(path: &Path) -> String {
    std::fs::read_to_string(path).unwrap_or_default()
}

fn text(path: &Path) -> String {
    path.to_string_lossy().into_owned()
}

// A catalog fixture in the shape the agent's file has, with one
// library of one movie and a poster beside it on the volume.
fn fixture(dir: &Path) -> (PathBuf, PathBuf) {
    let database = dir.join("state.db");
    let connection = rusqlite::Connection::open(&database).expect("open the fixture database");
    let schema = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../corrosion/schema/catalog.sql"
    );
    connection
        .execute_batch(&std::fs::read_to_string(schema).expect("read the schema"))
        .expect("apply the schema");
    connection
        .execute(
            "INSERT INTO movies (library, id, kind, title, sort_key, released, art, \
             duration, body) \
             VALUES ('drill/films', 'movie:path:one', 'movies', 'Vespera Coppice', \
             'vespera coppice', '1994', 'poster.jpg', 5400, \
             '{\"plot\":\"A plot.\",\"contentRating\":\"PG\"}')",
            (),
        )
        .expect("insert the fixture movie");

    // The page reads its backdrop, its logo, and its trailer off the files
    // table by role, so the fixture holds one of each beside the poster.
    // The trailer puts the Trailer button on the page, so a capture of the
    // page draws every glyph the playback row has.
    for (path, kind, role) in [
        ("backdrop.jpg", "image", "backdrop"),
        ("logo.png", "image", "logo"),
        ("trailer.mkv", "video", "trailer"),
    ] {
        connection
            .execute(
                "INSERT INTO files (library, path, type, role) VALUES ('drill/films', ?, ?, ?)",
                (path, kind, role),
            )
            .expect("insert the fixture file");
        connection
            .execute(
                "INSERT INTO file_items (library, path, item) \
                 VALUES ('drill/films', ?, 'movie:path:one')",
                (path,),
            )
            .expect("link the fixture file");
    }

    let volume = dir.join("volume");
    std::fs::create_dir_all(&volume).expect("the volume needs a directory");
    image::RgbImage::from_pixel(200, 300, image::Rgb([210, 140, 30]))
        .save(volume.join("poster.jpg"))
        .expect("write the fixture poster");
    image::RgbImage::from_pixel(640, 360, image::Rgb([40, 90, 160]))
        .save(volume.join("backdrop.jpg"))
        .expect("write the fixture backdrop");
    image::RgbImage::from_pixel(320, 90, image::Rgb([230, 230, 210]))
        .save(volume.join("logo.png"))
        .expect("write the fixture logo");

    (database, volume)
}
