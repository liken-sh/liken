// A cache that stands in the root of a volume, where an older release kept it,
// and a browser that keeps its own in a directory below.

use std::fs;
use std::os::unix::fs::symlink;
use std::path::{Path, PathBuf};

use tempfile::TempDir;

use super::super::*;
use super::{entry, key, resolve, write_rgb};
use crate::art::Fit;

struct Volume {
    dir: TempDir,
    source: PathBuf,
    key: Key,
}

impl Volume {
    // A volume with one picture in the cache of the older release, beside what a
    // filesystem and another program keep there.
    fn new() -> Self {
        let dir = TempDir::new().unwrap();
        let source = dir.path().join("poster.jpg");
        let key = key("poster.jpg", 24, 36, Fit::Cover);
        write_rgb(&source, 48, 72, [30, 80, 140]);
        for beside in ["lost+found", "index"] {
            fs::create_dir(dir.path().join(beside)).unwrap();
            fs::write(dir.path().join(beside).join("kept"), b"kept").unwrap();
        }
        let volume = Self { dir, source, key };
        assert!(matches!(volume.resolve(volume.root()), Result::Source(_)));
        volume
    }

    fn root(&self) -> &Path {
        self.dir.path()
    }

    fn art(&self) -> PathBuf {
        self.root().join("art")
    }

    fn old(&self) -> PathBuf {
        self.root().join("v1")
    }

    // The answer of a browser that starts with its cache in this directory.
    fn resolve(&self, cache: &Path) -> Result {
        resolve(
            &DiskCache::new(cache.to_path_buf()),
            &self.key,
            &self.source,
        )
    }

    fn keeps_what_is_not_the_cache(&self) -> bool {
        ["lost+found/kept", "index/kept", "poster.jpg"]
            .iter()
            .all(|file| self.root().join(file).is_file())
    }
}

#[test]
fn a_new_directory_takes_the_cache_that_stands_beside_it() {
    let volume = Volume::new();
    let shard = entry(volume.root(), &volume.key);
    fs::write(shard.with_file_name(".tmp-41-7"), b"partial").unwrap();

    assert!(matches!(volume.resolve(&volume.art()), Result::Cache(_)));

    assert!(!volume.old().exists());
    assert!(volume.keeps_what_is_not_the_cache());
}

// The person who runs the browser made the directory, so what stands beside it
// can be anything.
#[test]
fn a_directory_that_was_there_takes_nothing() {
    let volume = Volume::new();
    fs::create_dir(volume.art()).unwrap();

    assert!(matches!(volume.resolve(&volume.art()), Result::Source(_)));

    assert!(entry(volume.root(), &volume.key).is_file());
}

// What another program could have in a directory with the name `v1`.
enum Foreign {
    File,
    Directory,
    Link,
}

#[test]
fn a_directory_with_anything_but_the_cache_in_it_stays_whole() {
    let entry_name = format!("0a/{}", "0".repeat(62));
    let cases = [
        ("main.go", Foreign::File),
        ("docs", Foreign::Directory),
        ("0b", Foreign::Link),
        ("0a/notes", Foreign::File),
        ("0a/.tmp-notes", Foreign::File),
        (&entry_name, Foreign::Directory),
        (&entry_name, Foreign::Link),
    ];
    for (name, foreign) in cases {
        let volume = Volume::new();
        let path = volume.old().join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        match foreign {
            Foreign::File => fs::write(&path, b"").unwrap(),
            Foreign::Directory => fs::create_dir(&path).unwrap(),
            Foreign::Link => symlink(volume.root().join("index"), &path).unwrap(),
        }

        assert!(
            matches!(volume.resolve(&volume.art()), Result::Source(_)),
            "{name}"
        );

        assert!(entry(volume.root(), &volume.key).is_file(), "{name}");
        assert!(path.symlink_metadata().is_ok(), "{name}");
        assert!(volume.keeps_what_is_not_the_cache(), "{name}");
    }
}

#[test]
fn a_link_in_place_of_the_cache_is_not_followed() {
    let volume = Volume::new();
    let away = volume.root().join("away");
    fs::rename(volume.old(), &away).unwrap();
    symlink(&away, volume.old()).unwrap();

    assert!(matches!(volume.resolve(&volume.art()), Result::Source(_)));

    assert!(volume.old().is_symlink());
    assert!(entry(&volume.art(), &volume.key).is_file());
    assert!(!volume.art().join("v1").is_symlink());
}

// A directory with this name and no picture in it takes no space, and can be
// anyone's.
#[test]
fn an_empty_directory_stays() {
    let volume = Volume::new();
    fs::rename(volume.old(), volume.root().join("away")).unwrap();
    fs::create_dir_all(volume.old().join("0a")).unwrap();

    assert!(matches!(volume.resolve(&volume.art()), Result::Source(_)));

    assert!(volume.old().join("0a").is_dir());
}

#[test]
fn a_directory_below_a_missing_one_is_made() {
    let volume = Volume::new();

    let deep = volume.root().join("cache/art");
    assert!(matches!(volume.resolve(&deep), Result::Source(_)));

    assert!(entry(&deep, &volume.key).is_file());
}
