//! A directory that no name leads out of: neither `..`, an absolute path, nor a symbolic link.

use std::fs::File;
use std::io;
use std::os::fd::OwnedFd;
use std::path::Path;

use rustix::fs::{CWD, Mode, OFlags, ResolveFlags, openat, openat2, renameat};
use rustix::io::Errno;

pub struct Folder(OwnedFd);

impl Folder {
    pub fn open(path: &Path) -> io::Result<Self> {
        let flags = OFlags::DIRECTORY | OFlags::RDONLY | OFlags::CLOEXEC;
        Ok(Self(openat(CWD, path, flags, Mode::empty())?))
    }

    fn below(&self, name: &str, flags: OFlags, mode: Mode) -> io::Result<OwnedFd> {
        openat2(
            &self.0,
            name,
            flags | OFlags::CLOEXEC,
            mode,
            ResolveFlags::BENEATH,
        )
        .map_err(|error| match error {
            Errno::XDEV => io::Error::other("it leads out of its directory"),
            _ => error.into(),
        })
    }

    pub fn folder(&self, name: &str) -> io::Result<Self> {
        self.below(name, OFlags::DIRECTORY | OFlags::RDONLY, Mode::empty())
            .map(Self)
    }

    /// Opens something to read it. It can be a directory or a named pipe, for which nobody waits.
    pub fn open_file(&self, name: &str) -> io::Result<File> {
        self.below(name, OFlags::RDONLY | OFlags::NONBLOCK, Mode::empty())
            .map(File::from)
    }

    /// Creates a file, or empties the one that is there. A named pipe is an error, because the
    /// wait for its reader has no end.
    pub fn create(&self, name: &str) -> io::Result<File> {
        let flags = OFlags::WRONLY | OFlags::CREATE | OFlags::TRUNC | OFlags::NONBLOCK;
        let file = File::from(self.below(name, flags, Mode::from_raw_mode(0o644))?);
        if !file.metadata()?.is_file() {
            return Err(io::Error::other("it isn't a file"));
        }
        Ok(file)
    }

    /// Gives a file another name in this directory.
    pub fn rename(&self, from: &str, to: &str) -> io::Result<()> {
        Ok(renameat(&self.0, from, &self.0, to)?)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use rustix::fs::{FileType, mknodat};
    use std::fs;
    use std::os::unix::fs::symlink;

    #[test]
    fn no_name_leads_out_of_a_folder() {
        let directory = tempfile::tempdir().unwrap();
        let inside = directory.path().join("inside");
        fs::create_dir_all(inside.join("deeper")).unwrap();
        fs::write(directory.path().join("secret"), "").unwrap();
        fs::write(inside.join("file"), "").unwrap();
        symlink("../secret", inside.join("link")).unwrap();
        symlink("/etc/passwd", inside.join("absolute")).unwrap();
        symlink("file", inside.join("near")).unwrap();
        let folder = Folder::open(&inside).unwrap();
        for name in ["../secret", "link", "absolute", "/etc/passwd"] {
            let error = folder.open_file(name).unwrap_err();
            assert!(error.to_string().contains("leads out"), "{name}: {error}");
        }
        assert!(folder.folder("..").is_err());
        assert!(folder.open_file("near").is_ok());
        let missing = folder.open_file("none").unwrap_err();
        assert_eq!(missing.kind(), io::ErrorKind::NotFound);
        assert!(folder.folder("deeper").is_ok());
    }

    #[test]
    fn a_named_pipe_is_no_file_to_write() {
        let directory = tempfile::tempdir().unwrap();
        let pipe = directory.path().join("pipe");
        mknodat(CWD, &pipe, FileType::Fifo, Mode::RWXU, 0).unwrap();
        let folder = Folder::open(directory.path()).unwrap();
        assert!(folder.create("pipe").is_err());
        let _reader = folder.open_file("pipe").unwrap();
        let error = folder.create("pipe").unwrap_err();
        assert_eq!(error.to_string(), "it isn't a file");
    }
}
