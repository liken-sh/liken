use std::collections::HashSet;
use std::ffi::OsStr;
use std::fs::File;
use std::io;
use std::os::fd::OwnedFd;
use std::os::unix::ffi::OsStrExt;
use std::path::{Path, PathBuf};

use clock::error_text;
use rustix::fs::{CWD, Dir, FileType, Mode, OFlags, ResolveFlags, fstat, openat, openat2};
use rustix::io::Errno;

use crate::library::Refusal;

// The files can be anybody's, so each thing that we count has an end.
const MOST_ENTRIES: usize = 10_000; // files and directories of any kind
const DEEPEST: usize = 8; // directories in each other

/// A directory that no path and no link leads out of.
pub struct Root(OwnedFd);

impl Root {
    pub fn open(directory: &Path) -> io::Result<Self> {
        Ok(Self(openat(
            CWD,
            directory,
            OFlags::DIRECTORY | OFlags::CLOEXEC | OFlags::RDONLY,
            Mode::empty(),
        )?))
    }

    /// Opens what a path below the directory leads to. The name can be of a pipe or a
    /// device, and opening one could wait.
    pub fn open_file(&self, path: &Path) -> io::Result<File> {
        Ok(self.at(path, OFlags::RDONLY | OFlags::NONBLOCK)?.into())
    }

    fn at(&self, path: &Path, flags: OFlags) -> rustix::io::Result<OwnedFd> {
        // A path that somebody renames right now is tried again.
        loop {
            match openat2(
                &self.0,
                path,
                flags | OFlags::CLOEXEC,
                Mode::empty(),
                ResolveFlags::BENEATH,
            ) {
                Err(Errno::AGAIN | Errno::INTR) => {}
                opened => return opened,
            }
        }
    }
}

/// Says why a file can't be read, without its path.
pub fn reason_of(error: &io::Error) -> String {
    if error.raw_os_error() == Some(Errno::XDEV.raw_os_error()) {
        return "path escapes from parent".into();
    }
    error_text(error)
}

/// A MIDI file, by its path below the directory. The text shows a letter that is no
/// UTF-8 as a replacement character.
#[derive(Clone, Debug)]
pub struct Found {
    pub text: String,
    pub path: PathBuf,
}

/// Finds the MIDI files below a directory. It follows links, because the files of a
/// ConfigMap are links, and the root lets none lead outside.
pub struct Walk<'a> {
    pub root: &'a Root,
    /// Gets each directory before it's read.
    pub watch: &'a mut dyn FnMut(&Path),
    pub files: Vec<Found>,
    pub refused: Vec<Refusal>,
    seen: HashSet<(u64, u64)>, // the directories, by device and inode
    entries: usize,
}

impl<'a> Walk<'a> {
    pub fn new(root: &'a Root, watch: &'a mut dyn FnMut(&Path)) -> Self {
        Self {
            root,
            watch,
            files: Vec::new(),
            refused: Vec::new(),
            seen: HashSet::new(),
            entries: 0,
        }
    }

    pub fn directory(&mut self, path: &Path, depth: usize) {
        (self.watch)(path);
        let shown = if path.as_os_str().is_empty() {
            ".".into()
        } else {
            path.to_string_lossy().into_owned()
        };
        let below = if path.as_os_str().is_empty() {
            Path::new(".")
        } else {
            path
        };
        let mut names = match self.names_in(below) {
            Ok(names) => names,
            Err(error) => return self.refuse(shown, reason_of(&error)),
        };
        names.sort();
        for name in names {
            self.entries += 1;
            if self.entries > MOST_ENTRIES {
                if self.entries == MOST_ENTRIES + 1 {
                    let why = format!(
                        "there are more than {MOST_ENTRIES} files, and the others aren't read"
                    );
                    self.refuse(shown, why);
                }
                return;
            }
            // Such as .git, the ..data of a ConfigMap, and the ._ files of a Mac.
            if !name.starts_with(b".") {
                self.entry(path.join(OsStr::from_bytes(&name)), depth);
            }
        }
    }

    fn entry(&mut self, path: PathBuf, depth: usize) {
        let text = path.to_string_lossy().into_owned();
        let extension = text
            .rsplit('/')
            .next()
            .and_then(|name| name.rsplit_once('.'))
            .map(|(_, kind)| kind.to_lowercase());
        let is_midi = matches!(extension.as_deref(), Some("mid" | "midi"));
        let about = self.root.at(&path, OFlags::PATH).and_then(fstat);
        match about.map(|about| FileType::from_raw_mode(about.st_mode)) {
            Err(error) if is_midi => self.refuse(text, reason_of(&error.into())),
            Ok(FileType::Directory) if depth < DEEPEST => self.directory(&path, depth + 1),
            Err(_) | Ok(FileType::Directory) => {}
            Ok(_) if is_midi => self.files.push(Found { text, path }),
            Ok(_) => {}
        }
    }

    /// Returns the names in a directory, and none when a link led back to one that was
    /// read already. An endless directory costs no memory.
    fn names_in(&mut self, path: &Path) -> io::Result<Vec<Vec<u8>>> {
        let directory = self.root.at(path, OFlags::RDONLY)?;
        let about = fstat(&directory)?;
        if !self.seen.insert((about.st_dev, about.st_ino)) {
            return Ok(Vec::new());
        }
        let is_name = |name: &Vec<u8>| name != b"." && name != b"..";
        let entries = Dir::read_from(&directory)?
            .map(|entry| entry.map(|entry| entry.file_name().to_bytes().to_vec()));
        let most = MOST_ENTRIES.saturating_sub(self.entries) + 1;
        Ok(entries
            .filter(|name| name.as_ref().map_or(true, is_name))
            .take(most)
            .collect::<Result<_, _>>()?)
    }

    fn refuse(&mut self, file: String, why: String) {
        self.refused.push(Refusal { file, why });
    }
}
