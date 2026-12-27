// The budget has two parts. Composed pages have a quarter of it, and all the
// other art has the rest. A page at 4K is as large as hundreds of posters, so
// in one part the pages that a person opened would push the wall's posters
// out. Each part trims its own entries only, so neither can take from the
// other, and the two together never pass the budget, which a screen's volume
// can be only a little larger than.

use std::collections::HashMap;
use std::fs::{self, File};
use std::path::{Path, PathBuf};
use std::time::SystemTime;

use super::super::Fit;
use super::super::key::Key;

// The end of the name of a page's file. A start knows a page from its name
// and opens no file.
const PAGE: &str = ".page";

// The share of the budget the pages have, as one part in this many.
const PAGES: u64 = 4;

struct Entry {
    bytes: u64,
    // When the entry was written, or when a page was last read.
    modified: SystemTime,
}

// The entries of one part of the budget.
struct Part {
    entries: HashMap<PathBuf, Entry>,
    used: u64,
    budget: u64,
}

pub(super) struct Index {
    pages: Part,
    rest: Part,
}

impl Index {
    pub(super) fn scan(version: &Path, budget: usize) -> std::io::Result<Self> {
        let budget = u64::try_from(budget).unwrap_or(u64::MAX);
        let pages = budget / PAGES;
        let mut index = Self {
            pages: Part::new(pages),
            rest: Part::new(budget - pages),
        };
        for shard in fs::read_dir(version)? {
            let shard = shard?;
            let file_type = shard.file_type()?;
            if !file_type.is_dir() || !valid_shard(&shard.file_name().to_string_lossy()) {
                continue;
            }
            for file in fs::read_dir(shard.path())? {
                let file = file?;
                let file_type = file.file_type()?;
                let name = file.file_name();
                let name = name.to_string_lossy();
                if file_type.is_file() && name.starts_with(".tmp-") {
                    let _ = fs::remove_file(file.path());
                    continue;
                }
                if !file_type.is_file() || !valid_name(&name) {
                    continue;
                }
                let metadata = file.path().symlink_metadata()?;
                if !metadata.file_type().is_file() {
                    continue;
                }
                let path = file.path();
                let part = index.part(&path);
                part.record(path, metadata.len(), metadata.modified()?);
            }
        }
        index.pages.trim()?;
        index.rest.trim()?;
        Ok(index)
    }

    fn part(&mut self, path: &Path) -> &mut Part {
        match is_page(path) {
            true => &mut self.pages,
            false => &mut self.rest,
        }
    }

    pub(super) fn contains(&mut self, path: &Path) -> bool {
        self.part(path).entries.contains_key(path)
    }

    pub(super) fn forget(&mut self, path: &Path) {
        self.part(path).forget(path);
    }

    pub(super) fn published(
        &mut self,
        path: PathBuf,
        metadata: fs::Metadata,
    ) -> std::io::Result<()> {
        let part = self.part(&path);
        part.forget(&path);
        part.record(path, metadata.len(), metadata.modified()?);
        part.trim()
    }

    /// Mark a page as read now, so the pages a person comes back to stay the
    /// longest. The mark is the time of the file, which a restart reads with
    /// the size. A file that takes no mark is still a hit.
    pub(super) fn read(&mut self, path: &Path) {
        if !is_page(path) {
            return;
        }
        let now = SystemTime::now();
        if let Some(entry) = self.pages.entries.get_mut(path) {
            entry.modified = now;
            let _ = File::options()
                .write(true)
                .open(path)
                .and_then(|file| file.set_modified(now));
        }
    }

    #[cfg(test)]
    pub(super) fn used(&self) -> u64 {
        self.pages.used + self.rest.used
    }
}

impl Part {
    fn new(budget: u64) -> Self {
        Self {
            entries: HashMap::new(),
            used: 0,
            budget,
        }
    }

    fn forget(&mut self, path: &Path) {
        if let Some(entry) = self.entries.remove(path) {
            self.used = self.used.saturating_sub(entry.bytes);
        }
    }

    fn record(&mut self, path: PathBuf, bytes: u64, modified: SystemTime) {
        self.used = self.used.saturating_add(bytes);
        self.entries.insert(path, Entry { bytes, modified });
    }

    // One sort finds the order of every removal, because a start with a
    // smaller budget can remove thousands of entries.
    fn trim(&mut self) -> std::io::Result<()> {
        if self.used <= self.budget {
            return Ok(());
        }
        let mut oldest: Vec<(SystemTime, PathBuf)> = self
            .entries
            .iter()
            .map(|(path, entry)| (entry.modified, path.clone()))
            .collect();
        oldest.sort_unstable();
        for (_, path) in oldest {
            if self.used <= self.budget {
                break;
            }
            fs::remove_file(&path)?;
            self.forget(&path);
        }
        Ok(())
    }
}

pub(super) fn path(version: &Path, key: &Key) -> Option<PathBuf> {
    let digest = key.digest()?;
    let mut hex = String::with_capacity(64);
    for byte in digest {
        use std::fmt::Write;
        write!(&mut hex, "{byte:02x}").ok()?;
    }
    let shard = version.join(&hex[..2]);
    if matches!(key.fit, Fit::Ground(_)) {
        hex.push_str(PAGE);
    }
    Some(shard.join(&hex[2..]))
}

fn is_page(path: &Path) -> bool {
    path.extension().is_some_and(|end| end == &PAGE[1..])
}

pub(super) fn valid_shard(name: &str) -> bool {
    name.len() == 2 && name.bytes().all(|byte| byte.is_ascii_hexdigit())
}

pub(super) fn valid_name(name: &str) -> bool {
    let name = name.strip_suffix(PAGE).unwrap_or(name);
    name.len() == 62 && name.bytes().all(|byte| byte.is_ascii_hexdigit())
}
