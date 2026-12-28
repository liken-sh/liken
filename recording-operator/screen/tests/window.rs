//! Runs the program in a real window under cage, a wlroots compositor, on
//! its headless backend, with a server that stands in for `control`. Under
//! cargo-llvm-cov, these runs count the frame loop, the graphics setup, and
//! the stream toward the coverage floor. A test fails when cage is missing,
//! because a skip would hide that.

use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::Duration;

const BINARY: &str = env!("CARGO_BIN_EXE_studio-screen");

/// The longest a run may take, in seconds. A run that still goes on after
/// this hangs.
const CAP: &str = "30";

/// The files of one run. They stay when the test panics, so you can look at
/// them.
struct Workspace(PathBuf);

impl Workspace {
    fn new(name: &str) -> Self {
        let directory =
            std::env::temp_dir().join(format!("studio-screen-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&directory);
        std::fs::create_dir_all(&directory).expect("creating the directory of the run");
        Self(directory)
    }

    fn read(&self, name: &str) -> String {
        std::fs::read_to_string(self.0.join(name)).unwrap_or_default()
    }

    fn picture(&self, name: &str) -> image::RgbImage {
        let path = self.0.join(name);
        image::open(&path)
            .unwrap_or_else(|error| panic!("{}: {error}\n{}", path.display(), self.read("log")))
            .to_rgb8()
    }
}

impl Drop for Workspace {
    fn drop(&mut self) {
        if !std::thread::panicking() {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }
}

struct Run {
    exit: String,
    /// The user and system CPU time of the program, in seconds.
    cpu: f64,
}

/// Runs the program under cage and waits for it to end.
fn run(workspace: &Workspace, flags: &[&str], environment: &[(&str, &str)]) -> Run {
    run_beside(":", workspace, flags, environment)
}

/// Runs the program under cage beside a shell script that changes something
/// about the compositor. cage reports its own exit status, so the shell
/// writes the program's to a file. In the script, `$1` is the program.
fn run_beside(
    script: &str,
    workspace: &Workspace,
    flags: &[&str],
    environment: &[(&str, &str)],
) -> Run {
    let log = std::fs::File::create(workspace.0.join("log")).expect("creating the log");
    let status = Command::new("timeout")
        .args(["--kill-after=2", CAP, "cage", "--", "sh", "-c"])
        // `times` prints the time of the shell and then of its children. A
        // shell inside the shell keeps wlr-randr out of it.
        .arg(format!(
            r#"wlr-randr --output HEADLESS-1 --custom-mode 1920x1080
               ({script}) &
               exec sh -c '"$@"; echo $? > "$0/exit"; times > "$0/times"' "$0" "$@""#
        ))
        .arg(&workspace.0)
        .arg(BINARY)
        .args(flags)
        .envs(environment.iter().copied())
        .env_remove("WAYLAND_DISPLAY")
        .env("WLR_BACKENDS", "headless")
        .env("WLR_LIBINPUT_NO_DEVICES", "1")
        .stdout(Stdio::from(log.try_clone().expect("sharing the log")))
        .stderr(Stdio::from(log))
        .status()
        .expect("running cage on its headless backend");
    assert!(
        status.success(),
        "cage ended with {status}\n{}",
        workspace.read("log")
    );
    Run {
        exit: workspace.read("exit").trim().into(),
        cpu: cpu(&workspace.read("times")),
    }
}

/// The second line of the shell's `times`, such as `0m0.12s 0m0.05s`.
fn cpu(times: &str) -> f64 {
    let children = times.lines().nth(1).unwrap_or_default();
    children
        .split_whitespace()
        .filter_map(|field| field.strip_suffix('s')?.split_once('m'))
        .map(|(minutes, seconds)| {
            minutes.parse::<f64>().unwrap_or(f64::NAN) * 60.0
                + seconds.parse::<f64>().unwrap_or(f64::NAN)
        })
        .sum()
}

/// Serves `GET /screen` as `control` does: it repeats each example every
/// second, as often as its number says, and then closes the connection. The
/// next connection gets the next example. After the last one, nobody
/// answers. Returns the URL.
fn control(examples: &[(&str, usize)]) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").expect("binding a port");
    let url = format!("http://{}/screen", listener.local_addr().unwrap());
    let lines: Vec<(String, usize)> = examples
        .iter()
        .map(|(name, times)| (example(name), *times))
        .collect();
    std::thread::spawn(move || {
        for (line, times) in lines {
            loop {
                let (mut client, _) = listener.accept().expect("accepting the screen");
                let mut bytes = [0; 1024];
                let n = client.read(&mut bytes).expect("reading the request");
                // Model an older control that serves only the stream.
                if bytes[..n].starts_with(b"GET /overview ") {
                    let _ =
                        client.write_all(b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n");
                    continue;
                }
                serve(client, &line, times);
                break;
            }
        }
    });
    url
}

fn example(name: &str) -> String {
    let path = Path::new(env!("CARGO_MANIFEST_DIR")).join(format!("testdata/{name}.json"));
    std::fs::read_to_string(path).expect("reading an example")
}

fn serve(mut client: TcpStream, line: &str, times: usize) {
    let head = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n";
    let chunk = format!("{:x}\r\n{line}\r\n", line.len());
    client.write_all(head.as_bytes()).expect("answering");
    for _ in 0..times {
        // The screen may have ended its run.
        if client.write_all(chunk.as_bytes()).is_err() {
            return;
        }
        std::thread::sleep(Duration::from_secs(1));
    }
}

const RED: [u8; 3] = [0xc6, 0x2f, 0x2b];
const AMBER: [u8; 3] = [0xe0, 0x87, 0x2f];

#[test]
fn the_window_shows_the_stream_and_comes_back_after_it_ends() {
    let workspace = Workspace::new("stream");
    // The stream breaks off after eight seconds of Recording, and the next
    // connection is Interrupted. The window can start seconds later than the
    // stream on a slow machine.
    let url = control(&[("recording", 8), ("interrupted", 20)]);

    let run = run(
        &workspace,
        &[
            "--url",
            &url,
            "--capture",
            &workspace.0.to_string_lossy(),
            "--capture-at",
            "1,12",
            "--quit-after",
            "25",
        ],
        &[],
    );

    assert_eq!(run.exit, "0", "{}", workspace.read("log"));
    let recording = workspace.picture("001.00.png");
    assert_eq!(recording.dimensions(), (1920, 1080));
    assert_eq!(recording.get_pixel(5, 500).0, RED);
    let interrupted = workspace.picture("012.00.png");
    assert_eq!(interrupted.get_pixel(5, 50).0, AMBER);
    assert_ne!(interrupted.get_pixel(5, 500).0, RED);
}

/// Ready is on the screen for days, so it must cost almost nothing. The
/// bound leaves room for the start of the process, which takes most of the
/// time that this measures.
#[test]
fn a_ready_screen_draws_nothing_while_nothing_changes() {
    let workspace = Workspace::new("rest");
    let url = control(&[("ready", 20)]);

    let run = run(&workspace, &["--url", &url, "--quit-after", "10"], &[]);

    assert_eq!(run.exit, "0", "{}", workspace.read("log"));
    assert!(
        run.cpu < 3.0,
        "the program used {} s of CPU time in 10 s\n{}",
        run.cpu,
        workspace.read("log")
    );
}

/// Serves this example every second, and a wave for each layer that it names, as
/// `control` does.
fn control_with_waves(name: &str) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").expect("binding a port");
    let url = format!("http://{}/screen", listener.local_addr().unwrap());
    let line = example(name);
    std::thread::spawn(move || {
        for client in listener.incoming() {
            let (mut client, line) = (client.expect("accepting the screen"), line.clone());
            std::thread::spawn(move || {
                let mut bytes = [0; 1024];
                let n = client.read(&mut bytes).expect("reading the request");
                if bytes[..n].starts_with(b"GET /screen ") {
                    return serve(client, &line, 20);
                }
                let peaks = vec!["-12.5"; 400].join(",");
                let wave = format!("{{\"from\":0,\"peaks\":[{peaks}]}}\n");
                let answer = match &bytes[..n] {
                    ask if ask.starts_with(b"GET /waves?wave=l") => {
                        format!("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n{wave}")
                    }
                    _ => "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n".into(),
                };
                let _ = client.write_all(answer.as_bytes());
            });
        }
    });
    url
}

/// A song is open between the takes, sometimes for an hour, and the recorder on
/// the same machine is saving the room.
#[test]
fn a_song_gets_its_waves_and_then_costs_nothing() {
    let workspace = Workspace::new("song");
    let url = control_with_waves("page-song-nothing-heard");

    let run = run(
        &workspace,
        &[
            "--url",
            &url,
            "--capture",
            &workspace.0.to_string_lossy(),
            "--capture-at",
            "8",
            "--quit-after",
            "10",
        ],
        &[],
    );

    assert_eq!(run.exit, "0", "{}", workspace.read("log"));
    let picture = workspace.picture("008.00.png");
    // The ends of the first layer, above its rule.
    for x in [570, 1850] {
        assert_eq!(picture.get_pixel(x, 530).0, [0x56, 0x61, 0x6c], "at {x}");
    }
    assert!(
        run.cpu < 3.0,
        "the program used {} s of CPU time in 10 s",
        run.cpu
    );
}

/// No Linux build of wgpu has the backend that this names, so the window
/// gets no surface. A loop that polled would use as much CPU time as the
/// grace period is long.
#[test]
fn a_program_without_a_window_sleeps_through_its_grace_and_exits() {
    let workspace = Workspace::new("grace");
    let url = control(&[("ready", 20)]);

    let run = run(
        &workspace,
        &["--url", &url, "--quit-after", "25"],
        &[
            ("IDLE_WINDOW_GRACE_SECONDS", "3"),
            ("WGPU_BACKEND", "metal"),
        ],
    );

    assert_eq!(run.exit, "7", "{}", workspace.read("log"));
    assert!(
        run.cpu < 1.0,
        "the program used {} s of CPU time in a grace period of 3 s",
        run.cpu
    );
}

/// A dark screen draws nothing for hours, and the guard must tell it from one
/// that hangs. The grace period is 3 seconds here. The stream starts before the
/// window, and on a slow machine by seconds. So the dark page lasts for longer
/// than the captures of it need.
#[test]
fn a_dark_window_is_black_and_stays_until_the_stream_ends() {
    let workspace = Workspace::new("dark");
    let url = control(&[("ready-dark", 14), ("recording", 20)]);

    let run = run(
        &workspace,
        &[
            "--url",
            &url,
            "--capture",
            &workspace.0.to_string_lossy(),
            "--capture-at",
            "1,6,18",
        ],
        &[("IDLE_WINDOW_GRACE_SECONDS", "3")],
    );

    assert_eq!(run.exit, "0", "{}", workspace.read("log"));
    for name in ["001.00.png", "006.00.png"] {
        let picture = workspace.picture(name);
        assert!(picture.pixels().all(|pixel| pixel.0 == [0; 3]), "{name}");
    }
    assert_eq!(workspace.picture("018.00.png").get_pixel(5, 500).0, RED);
    // A loop that spins needs most of the 18 seconds. The program needs 4 on a
    // busy laptop, for a session that draws with the processor.
    assert!(run.cpu < 6.0, "the program used {} s of CPU time", run.cpu);
}

/// The compositor keeps the last picture of a client that draws no more, so
/// a picture that says Ready has to go away. The CPU time shows that the
/// loop doesn't spin until then.
#[test]
fn a_program_that_can_draw_no_more_ends_and_takes_its_picture_away() {
    let cases = [
        ("lost:1", "recording"),
        ("hung:1", "recording"),
        ("lost:1", "ready-dark"),
        ("hung:1", "ready-dark"),
    ];
    for (fault, page) in cases {
        let workspace = Workspace::new(&format!("{page}-{}", fault.replace(':', "-")));
        let url = control(&[(page, 20)]);

        let run = run(
            &workspace,
            &["--url", &url, "--quit-after", "25", "--fault", fault],
            &[("IDLE_WINDOW_GRACE_SECONDS", "3")],
        );

        let log = workspace.read("log");
        assert_eq!(run.exit, "8", "{fault}: {log}");
        assert!(
            log.contains("an old picture for 3 seconds"),
            "{fault}: {log}"
        );
        assert!(run.cpu < 2.0, "{fault}: {} s of CPU time", run.cpu);
    }
}

/// The guard prints its reason from a thread. A pod at its limit of processes
/// can't start one, and the program has to end all the same. The kernel
/// applies the limit to every user but root. The limit waits for the first
/// picture, because the GPU's driver starts threads of its own before that. The
/// second capture keeps the run from ending after the first one.
#[test]
fn a_program_that_can_start_no_thread_still_ends_when_it_can_draw_no_more() {
    let workspace = Workspace::new("no-threads");
    let url = control(&[("recording", 20)]);

    let run = run_beside(
        r#"for _ in $(seq 150); do [ -e "$0/000.50.png" ] && break; sleep 0.1; done
           for pid in $(pgrep -f "^$1 .*--quit-after 19"); do prlimit --pid "$pid" --nproc=1; done"#,
        &workspace,
        &[
            "--url",
            &url,
            "--quit-after",
            "19",
            "--fault",
            "lost:4",
            "--capture",
            &workspace.0.to_string_lossy(),
            "--capture-at",
            "0.5,18",
        ],
        &[("IDLE_WINDOW_GRACE_SECONDS", "3")],
    );

    assert_eq!(run.exit, "8", "{}", workspace.read("log"));
}

/// Nobody sees the window then, and the program must not end for it. A new
/// window could cover the one that somebody looks at.
#[test]
fn a_window_that_nobody_sees_stays_for_longer_than_the_grace() {
    let cases = [
        (
            "output-off",
            "sleep 1; wlr-randr --output HEADLESS-1 --off; sleep 9; wlr-randr --output HEADLESS-1 --on",
        ),
        (
            "covered",
            r#"sleep 1; "$1" --url http://127.0.0.1:1/screen --quit-after 9"#,
        ),
    ];
    for (name, script) in cases {
        let workspace = Workspace::new(name);
        let url = control(&[("recording", 20)]);

        let run = run_beside(
            script,
            &workspace,
            &["--url", &url, "--quit-after", "14"],
            &[("IDLE_WINDOW_GRACE_SECONDS", "5")],
        );

        assert_eq!(run.exit, "0", "{name}: {}", workspace.read("log"));
    }
}

#[test]
fn a_wrong_flag_ends_the_program_with_status_2() {
    let output = Command::new(BINARY)
        .arg("--wallpaper")
        .output()
        .expect("running the program");
    assert_eq!(output.status.code(), Some(2));
    let error = String::from_utf8_lossy(&output.stderr);
    assert!(error.contains("unknown flag --wallpaper"), "{error}");
}

#[test]
fn help_needs_no_compositor() {
    let output = Command::new(BINARY)
        .arg("--help")
        .env_remove("WAYLAND_DISPLAY")
        .output()
        .expect("running the program");
    assert!(output.status.success());
    assert!(String::from_utf8_lossy(&output.stdout).contains("--url URL"));
}
