//! How a file and a directory land on a volume.

use std::fs;
use std::io::ErrorKind;
use std::os::unix::fs::{MetadataExt, symlink};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use tempfile::{TempDir, tempdir};
use volume::{Error, Time, Volume, names};

fn volume() -> Volume {
    Volume::new("movies-enrich")
}

fn put(path: &Path, text: &str) {
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, text).unwrap();
}

fn text(path: &Path) -> String {
    fs::read_to_string(path).unwrap()
}

fn names_in(directory: &Path) -> Vec<String> {
    let entries = fs::read_dir(directory).unwrap();
    let mut names: Vec<_> = entries
        .map(|entry| entry.unwrap().file_name().into_string().unwrap())
        .collect();
    names.sort();
    names
}

fn age(path: &Path, seconds: i64) {
    let time = Time::from_unix(seconds).system();
    fs::File::open(path).unwrap().set_modified(time).unwrap();
}

/// A folder with one file.
fn held(name: &str, text: &str) -> (TempDir, PathBuf) {
    let dir = tempdir().unwrap();
    let path = dir.path().join(name);
    put(&path, text);
    (dir, path)
}

#[test]
fn a_write_replaces_a_file_and_leaves_nothing_else() {
    let (dir, target) = held("movie.nfo", "old");

    volume().write(&target, b"new").unwrap();

    assert_eq!(text(&target), "new");
    assert_eq!(names_in(dir.path()), ["movie.nfo"]);
}

#[test]
fn the_same_bytes_leave_the_file_as_it_is() {
    let (_dir, target) = held("movie.nfo", "same");
    let before = fs::metadata(&target).unwrap().ino();

    volume().write(&target, b"same").unwrap();

    assert_eq!(fs::metadata(&target).unwrap().ino(), before);
}

#[test]
fn a_link_to_the_same_bytes_becomes_a_file() {
    let (dir, other) = held("other", "same");
    let target = dir.path().join("movie.nfo");
    symlink(&other, &target).unwrap();

    volume().write(&target, b"same").unwrap();

    assert!(fs::symlink_metadata(&target).unwrap().is_file());
}

#[test]
fn a_write_does_not_follow_a_link_at_its_temporary_file() {
    let (dir, other) = held("other", "kept");
    let target = dir.path().join("movie.nfo");
    let volume = volume();
    symlink(&other, volume.temporary(&target)).unwrap();

    volume.write(&target, b"new").unwrap_err();

    assert_eq!(text(&other), "kept");
}

#[test]
fn the_name_of_a_temporary_file_is_hidden_and_has_the_job() {
    let cases = [
        (volume(), ".movie.nfo.liken-tmp-movies-enrich-"),
        (Volume::new(""), ".movie.nfo.liken-tmp-job-"),
    ];
    for (volume, start) in cases {
        let temporary = volume.temporary(Path::new("/films/A/movie.nfo"));
        assert_eq!(temporary.parent(), Some(Path::new("/films/A")));
        let name = temporary.file_name().unwrap().to_str().unwrap();
        assert!(name.starts_with(start), "{name}");
        assert!(names::is_partial(name));
    }
}

#[test]
fn two_writers_of_one_name_have_temporary_files_of_their_own() {
    let dir = tempdir().unwrap();
    let target = dir.path().join("One (2001).trickplay");
    let (one, other) = (volume(), volume());

    let staging = one.stage_tree(&target).unwrap();
    put(&staging.join("0.jpg"), "one");
    other.stage_tree(&target).unwrap();

    assert_eq!(text(&staging.join("0.jpg")), "one");
    assert_eq!(one.clone().temporary(&target), one.temporary(&target));
}

#[test]
fn two_writers_of_one_name_can_write_one_file_at_once() {
    let dir = tempdir().unwrap();
    let target = dir.path().join("gallery.json");
    let whole = ["a".repeat(50_000), "b".repeat(70_000)];

    std::thread::scope(|scope| {
        for bytes in &whole {
            scope.spawn(|| {
                let volume = volume();
                for _ in 0..50 {
                    volume.write(&target, bytes.as_bytes()).unwrap();
                    assert!(whole.contains(&text(&target)), "half a file landed");
                }
            });
        }
    });

    assert_eq!(names_in(dir.path()), ["gallery.json"]);
}

#[test]
fn a_write_fails_where_there_is_no_directory() {
    let dir = tempdir().unwrap();

    let error = volume().write(&dir.path().join("gone/movie.nfo"), b"x");

    assert!(error.unwrap_err().not_found());
}

#[test]
fn a_file_is_created_only_once() {
    let dir = tempdir().unwrap();
    let target = dir.path().join("poster.jpg");

    assert!(volume().create_once(&target, b"first").unwrap());
    assert!(!volume().create_once(&target, b"second").unwrap());

    assert_eq!(text(&target), "first");
    assert_eq!(names_in(dir.path()), ["poster.jpg"]);
}

#[test]
fn a_file_is_created_in_a_directory_that_is_not_there() {
    let dir = tempdir().unwrap();
    let liken = dir.path().join(".liken");

    assert!(volume().create_into(&liken, "a.yaml", b"first").unwrap());
    assert!(!volume().create_into(&liken, "a.yaml", b"second").unwrap());

    assert_eq!(text(&liken.join("a.yaml")), "first");
}

#[test]
fn a_file_on_the_disk_is_created_only_once() {
    let dir = tempdir().unwrap();
    let pulled = volume().hidden_temporary(dir.path(), "pull");
    let target = dir.path().join("trailers/Trailer.mp4");
    put(&pulled, "first");

    assert!(volume().create_once_from(&pulled, &target).unwrap());
    assert!(!volume().create_once_from(&pulled, &target).unwrap());
    volume()
        .create_once_from(&target, &dir.path().join("x.mp4"))
        .unwrap_err();

    assert_eq!(text(&target), "first");
}

#[test]
fn only_a_temporary_file_of_the_same_directory_lands() {
    let dir = tempdir().unwrap();
    let target = dir.path().join("Trailer.mp4");
    let temporary = volume().temporary(&target);
    put(&temporary, "video");

    let elsewhere = dir.path().join("trailers/Trailer.mp4");
    assert!(matches!(
        volume().land(&temporary, &elsewhere),
        Err(Error::Refused(_))
    ));
    volume().land(&temporary, &target).unwrap();
    assert!(matches!(
        volume().land(&target, &elsewhere),
        Err(Error::Refused(_))
    ));

    assert_eq!(text(&target), "video");
}

#[test]
fn only_a_partial_file_of_its_target_lands() {
    let dir = tempdir().unwrap();
    let target = dir.path().join(".liken/titles/film.mkv.jsonl");
    let partial = names::partial(&target, "titles-7x-2");
    put(&partial, "{}");

    let other = dir.path().join(".liken/titles/other.mkv.jsonl");
    assert!(matches!(
        volume().land_partial(&partial, &other),
        Err(Error::Refused(_))
    ));
    volume().land_partial(&partial, &target).unwrap();

    assert_eq!(text(&target), "{}");
    assert_eq!(names_in(target.parent().unwrap()), ["film.mkv.jsonl"]);
}

#[test]
fn no_write_makes_the_folder_of_a_title_that_is_gone() {
    let dir = tempdir().unwrap();
    let folder = dir.path().join("Quiet Harbor [1931]");
    let volume = volume();

    let failures = [
        volume.update_ledger(&folder, "color", |_| {}).err(),
        volume.check_ledger(&folder, "color").err(),
        volume
            .write_into(&folder.join(".liken/dialogue"), "a.srt", b"x")
            .err(),
        volume
            .create_into(&folder.join(".liken"), "a.yaml", b"x")
            .err(),
        volume.make_directory(&folder.join("trailers")).err(),
        volume.stage_tree(&folder.join("Film.trickplay")).err(),
    ];

    for failure in failures {
        assert!(failure.unwrap().not_found());
    }
    assert!(!folder.exists());
}

#[test]
fn the_first_write_for_a_person_makes_every_directory() {
    let dir = tempdir().unwrap();
    let entry = dir.path().join(".contributors/jo/jo-doe/.liken");

    volume().make_directory(&entry).unwrap();
    volume().make_directory(&entry).unwrap();

    assert!(entry.is_dir());
}

#[test]
fn no_directory_goes_below_a_file() {
    let (_dir, file) = held("movie.nfo", "x");

    volume().make_directory(&file.join(".liken")).unwrap_err();
}

fn with_line(now: Option<&[u8]>, line: &str) -> Result<Option<Vec<u8>>, Error> {
    Ok(Some([now.unwrap_or_default(), line.as_bytes()].concat()))
}

#[test]
fn an_update_changes_what_is_there_or_creates_it() {
    let (dir, target) = held("probe.yaml", "one\n");
    let created = dir.path().join("new.yaml");

    let landed = volume()
        .update(&target, |now| with_line(now, "two\n"))
        .unwrap();
    volume()
        .update(&created, |now| with_line(now, "one\n"))
        .unwrap();

    assert_eq!(landed.unwrap(), b"one\ntwo\n");
    assert_eq!(text(&target), "one\ntwo\n");
    assert_eq!(text(&created), "one\n");
    assert_eq!(names_in(dir.path()), ["new.yaml", "probe.yaml"]);
}

#[test]
fn an_update_keeps_the_change_of_a_faster_writer() {
    let (_dir, target) = held("probe.yaml", "one\n");
    let mut raced = false;

    let landed = volume().update(&target, |now| {
        if !raced {
            raced = true;
            put(&target, "one\nother\n");
        }
        with_line(now, "mine\n")
    });

    assert_eq!(landed.unwrap().unwrap(), b"one\nother\nmine\n");
    assert_eq!(text(&target), "one\nother\nmine\n");
}

#[test]
fn an_update_gives_up_on_a_file_that_changes_each_time() {
    let (dir, target) = held("probe.yaml", "start\n");
    let mut tries = 0;

    let failed = volume().update(&target, |now| {
        tries += 1;
        put(&target, &format!("other {tries}\n"));
        with_line(now, "mine\n")
    });

    assert!(matches!(failed, Err(Error::Raced(_))));
    assert_eq!((tries, text(&target).as_str()), (5, "other 5\n"));
    assert_eq!(names_in(dir.path()), ["probe.yaml"]);
}

#[test]
fn an_update_without_a_change_or_with_an_error_writes_nothing() {
    let (_dir, target) = held("probe.yaml", "one\n");
    let before = fs::metadata(&target).unwrap().ino();

    let same = volume()
        .update(&target, |now| Ok(now.map(<[u8]>::to_vec)))
        .unwrap();
    let nothing = volume().update(&target, |_| Ok(None)).unwrap();
    let failed = volume().update(&target, |_| Err(Error::other("no")));

    assert_eq!(
        (same.unwrap(), nothing.unwrap()),
        (b"one\n".to_vec(), b"one\n".to_vec())
    );
    assert_eq!(failed.unwrap_err().to_string(), "no");
    assert_eq!(fs::metadata(&target).unwrap().ino(), before);
}

#[test]
fn a_staged_directory_lands_only_once() {
    let (dir, volume) = (tempdir().unwrap(), volume());
    let target = dir.path().join("One (2001).trickplay");
    for (sheet, lands) in [("first", true), ("second", false)] {
        let staging = volume.stage_tree(&target).unwrap();
        put(&staging.join("320 - 10x10/0.jpg"), sheet);

        assert_eq!(volume.create_tree(&target).unwrap(), lands);
    }

    assert_eq!(text(&target.join("320 - 10x10/0.jpg")), "first");
    assert_eq!(names_in(dir.path()), ["One (2001).trickplay"]);
}

#[test]
fn a_new_staging_has_nothing_of_the_last_one() {
    let (dir, volume) = (tempdir().unwrap(), volume());
    let target = dir.path().join("One (2001).trickplay");
    put(&volume.stage_tree(&target).unwrap().join("old.jpg"), "x");

    let staging = volume.stage_tree(&target).unwrap();

    assert_eq!(names_in(&staging), Vec::<String>::new());
}

#[test]
fn a_directory_that_nobody_staged_is_an_error() {
    let (dir, file) = held("One (2001)", "a file");

    volume()
        .create_tree(&dir.path().join("x.trickplay"))
        .unwrap_err();
    volume().create_tree(&file.join("x.trickplay")).unwrap_err();
}

#[test]
fn a_thumbnail_of_an_earlier_file_is_replaced() {
    let (dir, target) = held("S01E01-thumb.jpg", "old");
    age(&target, 1_000);
    let volume = volume();

    assert!(!volume.replace_earlier_file(&target, b"new", 1_000).unwrap());
    assert!(volume.replace_earlier_file(&target, b"new", 1_001).unwrap());
    let absent = dir.path().join("S01E02-thumb.jpg");
    assert!(volume.replace_earlier_file(&absent, b"new", 0).unwrap());
    let poster = dir.path().join("poster.jpg");
    assert!(matches!(
        volume.replace_earlier_file(&poster, b"new", i64::MAX),
        Err(Error::Refused(_))
    ));

    assert_eq!(text(&target), "new");
}

#[test]
fn an_image_that_somebody_changed_stays() {
    let (_dir, target) = held("poster.jpg", "theirs");
    age(&target, 1_000);
    let volume = volume();

    let earlier = volume.replace_own_file(&target, b"new", Time::from_unix(999));
    assert!(!earlier.unwrap());
    let own = volume.replace_own_file(&target, b"new", Time::from_unix(1_000));
    assert!(own.unwrap());

    assert_eq!(text(&target), "new");
}

#[test]
fn the_tiles_of_an_earlier_file_are_replaced() {
    let (dir, volume) = (tempdir().unwrap(), volume());
    let target = dir.path().join("One (2001).trickplay");
    let now = Time::now().unix();
    for (sheet, before, lands) in [
        ("first", 0, true),
        ("second", now + 3_600, true),
        ("third", now - 3_600, false),
    ] {
        put(&volume.stage_tree(&target).unwrap().join("0.jpg"), sheet);

        assert_eq!(volume.replace_earlier_tree(&target, before).unwrap(), lands);
    }

    assert_eq!(text(&target.join("0.jpg")), "second");
    assert_eq!(names_in(dir.path()), ["One (2001).trickplay"]);
    volume.replace_earlier_tree(dir.path(), now).unwrap_err();
}

#[test]
fn one_writer_at_a_time_has_the_lock_of_an_nfo() {
    let dir = tempdir().unwrap();
    let locking = volume().with_locks(dir.path());
    let nfo = Path::new("/films/A (1927)/movie.nfo");
    let locked = locking.lock_nfo(nfo).unwrap();
    let file = names_in(&dir.path().join("nfo")).remove(0);
    let other = fs::File::open(dir.path().join("nfo").join(&file)).unwrap();

    let held = other.try_lock().is_err();
    drop(locked);

    // An earlier release makes the same name, so two clusters that share a volume can differ.
    assert_eq!(file, "52bd020e868160b6aeffb74012a22cb8.lock");
    assert!(held);
    other.try_lock().unwrap();
}

#[test]
fn a_volume_without_a_directory_for_locks_has_nothing_to_wait_for() {
    let _first = volume().lock_nfo(Path::new("movie.nfo")).unwrap();
    let _second = volume().lock_nfo(Path::new("movie.nfo")).unwrap();
}

#[test]
fn an_error_says_the_path_and_whether_it_is_there() {
    let dir = tempdir().unwrap();
    let path = dir.path().join("gone");

    let error = volume::change_time(&path).unwrap_err();

    assert!(error.to_string().starts_with(path.to_str().unwrap()));
    assert!(matches!(&error, Error::Io { source, .. } if source.kind() == ErrorKind::NotFound));
    assert!(std::error::Error::source(&error).is_some());
    assert!(volume::change_time(dir.path()).unwrap() > 0);
    let later = SystemTime::now() + Duration::from_secs(5);
    assert!(volume::lazy_change_time(&path)() <= Time::from(later).unix());
}
