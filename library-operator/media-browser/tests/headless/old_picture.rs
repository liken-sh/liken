// A compositor keeps showing the last picture of a client that draws no more,
// so a browser that can't draw has to end, and one that nobody sees has to
// stay.

use super::screens::STATUS_TOPIC;
use super::*;

// The key at 2 s changes the picture after the fault. The CPU time shows that
// the loop doesn't spin until the browser ends.
#[test]
fn a_browser_that_can_draw_no_more_ends_and_takes_its_picture_away() {
    for fault in ["lost:1", "hung:1"] {
        let dir = workspace(&fault.replace(':', "-"));

        let run = headless_with(
            &dir,
            &[("WINDOW_GRACE_SECONDS", "3")],
            &[
                "--fault",
                fault,
                "--script",
                "2:down",
                "--size",
                "1920x1080",
                "--quit-after",
                "20",
            ],
        );

        assert_eq!(run.exit, "8", "{fault}: {}", run.log);
        assert!(
            run.log.contains("an old picture for 3 seconds"),
            "{fault}: {}",
            run.log
        );
        assert!(
            run.cpu < 4.0,
            "{fault}: {} s of CPU time\n{}",
            run.cpu,
            run.log
        );
    }
}

// The keys move focus every half second, so the browser has frames to draw
// the whole time.
const KEYS: &str = "1:down,1.5:up,2:down,2.5:up,3:down,3.5:up,4:down,4.5:up,5:down,5.5:up,\
                    6:down,6.5:up,7:down,7.5:up,8:down,8.5:up,9:down,9.5:up,10:down,10.5:up,\
                    11:down,11.5:up,12:down,12.5:up,13:down";

// A new window could cover the film that somebody watches, so the browser must
// not end under it.
#[test]
fn a_window_that_nobody_sees_stays_for_longer_than_the_grace() {
    let cases = [
        (
            "output-off",
            "sleep 1; wlr-randr --output HEADLESS-1 --off; sleep 9; wlr-randr --output HEADLESS-1 --on",
        ),
        ("window-covered", r#"sleep 1; "$BROWSER" --quit-after 9"#),
    ];
    for (name, script) in cases {
        let dir = workspace(name);

        let run = headless_beside(
            script,
            &dir,
            &[("WINDOW_GRACE_SECONDS", "5")],
            &[
                "--script",
                KEYS,
                "--size",
                "1920x1080",
                "--quit-after",
                "14",
            ],
        );

        assert_eq!(run.exit, "0", "{name}: {}", run.log);
    }
}

// Under a film the browser draws nothing on purpose, and the keys leave its
// picture out of date for as long as the film runs.
#[test]
fn a_browser_under_a_film_stays_for_longer_than_the_grace() {
    let dir = workspace("under-a-film");
    let broker = broker::publishing(STATUS_TOPIC, r#"{"activity":"Playing"}"#);

    let run = headless_with(
        &dir,
        &[
            ("WINDOW_GRACE_SECONDS", "5"),
            ("MEDIA_BUS_ADDRESS", &broker.address),
            ("MEDIA_PLAYER_NAME", "den"),
            ("MEDIA_PLAYER_STATUS_TOPIC", STATUS_TOPIC),
        ],
        &[
            "--script",
            KEYS,
            "--size",
            "1920x1080",
            "--quit-after",
            "14",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
}

// A film hides the browser, so a lost device harms nobody until the film ends.
// Ending at once would put a new window over the film.
#[test]
fn a_browser_that_loses_its_device_under_a_film_ends_after_the_film() {
    let dir = workspace("lost-under-a-film");
    let broker = broker::publishing_in_turn(
        STATUS_TOPIC,
        &[
            (0, r#"{"activity":"Playing"}"#),
            (9, r#"{"activity":"Idle"}"#),
        ],
    );

    let run = headless_with(
        &dir,
        &[
            ("WINDOW_GRACE_SECONDS", "5"),
            ("MEDIA_BUS_ADDRESS", &broker.address),
            ("MEDIA_PLAYER_NAME", "den"),
            ("MEDIA_PLAYER_STATUS_TOPIC", STATUS_TOPIC),
        ],
        &[
            "--fault",
            "lost:1",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "8", "{}", run.log);
    assert!(
        run.seconds > 9.0,
        "the browser ended after {} s, before the film did\n{}",
        run.seconds,
        run.log
    );
}

// A busy compositor holds every buffer for a while, and the browser then has
// no frame to draw into. A new browser couldn't draw either, so this one
// waits. The parent of the shell is cage, and it stops only once the browser
// had the time to draw its first frame.
#[test]
fn a_compositor_that_stalls_for_longer_than_the_grace_keeps_its_browser() {
    let dir = workspace("stalled");

    let run = headless_beside(
        "sleep 4; kill -STOP $PPID; sleep 9; kill -CONT $PPID",
        &dir,
        &[("WINDOW_GRACE_SECONDS", "5")],
        &[
            "--script",
            KEYS,
            "--size",
            "1920x1080",
            "--quit-after",
            "16",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
}

// On wgpu's GL backend, presenting a frame waits until somebody can see the
// window, which looks like a hung driver to the guard.
#[test]
fn a_hidden_window_on_the_gl_backend_stays_for_longer_than_the_grace() {
    let dir = workspace("gl");

    let run = headless_beside(
        "sleep 1; wlr-randr --output HEADLESS-1 --off; sleep 9; wlr-randr --output HEADLESS-1 --on",
        &dir,
        &[("WINDOW_GRACE_SECONDS", "5"), ("WGPU_BACKEND", "gl")],
        &[
            "--script",
            KEYS,
            "--size",
            "1920x1080",
            "--quit-after",
            "14",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    assert_eq!(
        run.log.matches("draws with OpenGL").count(),
        1,
        "{}",
        run.log
    );
}

// The guard prints its reason from a thread. A pod at its limit of processes
// can't start one, and the browser has to end all the same. The kernel applies
// the limit to every user but root.
//
// The limit waits for the first picture, because the GPU's driver starts
// threads of its own before that. The second capture keeps the run from ending
// after the first one.
#[test]
fn a_browser_that_can_start_no_thread_still_ends_when_it_can_draw_no_more() {
    let dir = workspace("no-threads");
    let frames = text(&dir);

    let run = headless_beside(
        &format!(
            r#"for _ in $(seq 150); do [ -e "{frames}/000.50.png" ] && break; sleep 0.1; done
               for pid in $(pgrep -f "^$BROWSER .*--quit-after 19"); do prlimit --pid "$pid" --nproc=1; done"#
        ),
        &dir,
        &[("WINDOW_GRACE_SECONDS", "3")],
        &[
            "--fault",
            "lost:4",
            "--capture",
            &frames,
            "--capture-at",
            "0.5,18",
            "--size",
            "1920x1080",
            "--quit-after",
            "19",
        ],
    );

    assert_eq!(run.exit, "8", "{}", run.log);
}

// A library's volume can be a network share that doesn't answer. A read of a
// FIFO that nobody writes to waits the same way.
#[test]
fn a_biography_that_never_arrives_doesnt_stop_the_browser() {
    let dir = workspace("biography");
    let (database, volume) = fixture(&dir);
    let entry = volume.join(".contributors/one");
    std::fs::create_dir_all(&entry).expect("the person's directory");
    let made = Command::new("mkfifo")
        .arg(entry.join("biography.txt"))
        .status()
        .expect("mkfifo runs");
    assert!(made.success(), "mkfifo ended with {made}");
    rusqlite::Connection::open(&database)
        .and_then(|connection| {
            connection.execute_batch(
                "INSERT INTO contributors (library, path, name, biography) \
                 VALUES ('drill/films', '.contributors/one', 'Ada Coppice', 1);
                 INSERT INTO credits (library, item, billing, contributor, name, part, role) \
                 VALUES ('drill/films', 'movie:path:one', 0, '.contributors/one', \
                 'Ada Coppice', 'actor', 'One');",
            )
        })
        .expect("insert the person");

    let run = headless_with(
        &dir,
        &[("WINDOW_GRACE_SECONDS", "5")],
        &[
            "--catalog",
            &text(&database),
            "--updates",
            "http://127.0.0.1:1",
            "--library-root",
            &format!("drill/films={}", text(&volume)),
            "--script",
            "0.5:enter,1.4:down,1.6:down,1.8:down,2.2:enter,4:up,5:down,6:up",
            "--size",
            "1920x1080",
            "--quit-after",
            "12",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    assert!(run.log.contains("opened the person page of"), "{}", run.log);
}
