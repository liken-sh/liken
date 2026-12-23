// Libraries on volumes that do not answer. A named pipe stands for a file
// on one: the read of it waits until something writes to the pipe.

use rustix::fs::{CWD, FileType, Mode, mknodat};

use super::*;

impl Screen {
    // The text of a video, on a volume that is away.
    fn hung(&self, base: &str) -> PathBuf {
        let path = self.root().join(format!("{base}.srt"));
        let _ = fs::remove_file(&path);
        mknodat(CWD, &path, FileType::Fifo, Mode::RUSR | Mode::WUSR, 0).unwrap();
        path
    }
}

#[test]
fn a_library_that_does_not_answer_holds_back_no_other() {
    let screen = Screen::new();
    screen.film_named(1, 9.0);
    screen.film(2, 5.0, "Bring the kettle.");
    screen.episodes(1, "s1e1", &[1], "Bring the lantern.");
    let pipe = screen.hung("film-1");
    let changes = Arc::new(Shared::default());
    let mut keeper = Keeper::new(Arc::new(screen.files()), changes.clone(), PATIENCE);

    assert_eq!(keeper.pass(Instant::now()).unwrap(), Pass::Pending);
    assert!(screen.finds("bring the lantern"));
    // The next pass leaves the library alone and reads the other again.
    screen.episodes(1, "s1e2", &[2], "Bring the rope.");
    assert_eq!(keeper.pass(Instant::now()).unwrap(), Pass::Pending);
    assert!(screen.finds("bring the rope"));
    assert!(!screen.finds("bring the kettle"));

    // The volume comes back, which asks for a pass with no retry to wait
    // for.
    assert_eq!(*changes.revision.lock().unwrap(), 0);
    fs::write(&pipe, "").unwrap();
    let revision = changes.revision.lock().unwrap();
    let (revision, _) = changes
        .signal
        .wait_timeout_while(revision, Duration::from_secs(10), |revision| *revision == 0)
        .unwrap();
    assert_eq!(*revision, 1);
    drop(revision);
    fs::remove_file(&pipe).unwrap();
    screen.text("film-1", "Bring the boat.", WRITTEN);
    assert_eq!(keeper.pass(Instant::now()).unwrap(), Pass::Done);
    assert!(screen.finds("bring the kettle"));
}

#[test]
fn a_stop_ends_a_build() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    let changes = Arc::new(Shared::default());
    let mut keeper = Keeper::new(Arc::new(screen.files()), changes.clone(), PATIENCE);
    changes.halt();
    assert_eq!(keeper.pass(Instant::now()).unwrap(), Pass::Pending);
    assert_eq!(screen.indexed(), 0);
}
