//! What the answers of the sources change: the list in the ledger, and the tags of the `.nfo` file.

use nfo::case::equal;
use volume::ledger::{Keyword, Names};

/// What one source said about a title.
pub(super) struct Answer {
    pub source: &'static str,
    pub said: Said,
}

pub(super) enum Said {
    Names(Vec<String>),
    /// The title has no id to ask with. That says nothing about its keywords.
    NoId,
    Failed,
}

/// The new list of the ledger, and the tags to add and to take out.
#[derive(Debug, Default, PartialEq)]
pub(super) struct Merge {
    pub entries: Vec<Keyword>,
    pub add: Vec<String>,
    pub drop: Vec<String>,
}

fn at<'a>(entries: &'a [Keyword], name: &str) -> Option<&'a Keyword> {
    entries.iter().find(|entry| equal(&entry.name, name))
}

impl Merge {
    /// Other programs and people write tags too. So the fact adds a tag that is not there, and takes
    /// out only one that it wrote and that no source gives any more. `tags` are those of the file.
    pub(super) fn of(held: &[Keyword], tags: &[String], answers: &[Answer]) -> Self {
        let mut merge = Self::default();
        let named = named(held, answers);
        let has = |name: &str| tags.iter().any(|tag| equal(tag, name));
        for mut entry in named.iter().cloned() {
            let before = at(held, &entry.name);
            let present = has(&entry.name);
            if let Some(before) = before {
                // The file has the letters that the fact wrote, whatever the source says now.
                entry.name.clone_from(&before.name);
                (entry.existing, entry.removed) = (before.existing, before.removed);
            }
            let removed = before.is_some_and(|before| before.removed);
            let written_again =
                before.is_none_or(|before| before.pending || rewritten(tags, held, before));
            if present {
                if before.is_none() || removed {
                    (entry.existing, entry.removed) = (true, false);
                }
            } else if !removed {
                if written_again {
                    entry.existing = false;
                    merge.add.push(entry.name.clone());
                } else {
                    entry.removed = true;
                }
            }
            merge.entries.push(entry);
        }
        for before in held {
            if at(&named, &before.name).is_some() || before.existing {
                continue;
            }
            if before.removed {
                // A source can give the keyword again, and the person still doesn't want the tag. One
                // that they put back is theirs.
                if !has(&before.name) {
                    merge.entries.push(before.clone());
                }
            } else if tags.contains(&before.name) {
                merge.drop.push(before.name.clone());
            }
        }
        merge
    }

    /// The list from before, with a mark on each tag that is about to change in the file. The ledger
    /// has it while the file is written, so a run that ends between the two leaves no tag that
    /// nobody knows, and blames nobody for one that the fact took out.
    pub(super) fn pending(&self, held: &[Keyword]) -> Vec<Keyword> {
        let mut held = held.to_vec();
        for name in &self.add {
            let mut entry = at(&self.entries, name).cloned().unwrap_or_default();
            entry.pending = true;
            held.retain(|before| !equal(&before.name, name));
            held.push(entry);
        }
        for entry in held
            .iter_mut()
            .filter(|entry| self.drop.contains(&entry.name))
        {
            entry.pending = true;
        }
        held
    }
}

/// Every keyword once, with the sources that gave it, in their order. What a source gave before
/// stays where it gave no answer. Two keywords that differ only in the case of a letter are one.
fn named(held: &[Keyword], answers: &[Answer]) -> Vec<Keyword> {
    let mut entries: Vec<Keyword> = Vec::new();
    let mut give = |name: &str, source: &str| {
        let name = one_line(name);
        if name.is_empty() {
            return;
        }
        let place = entries
            .iter()
            .position(|entry| equal(&entry.name, &name))
            .unwrap_or_else(|| {
                entries.push(Keyword {
                    name,
                    ..Keyword::default()
                });
                entries.len() - 1
            });
        let provider: &mut Names = &mut entries[place].provider;
        if !provider.iter().any(|held| held == source) {
            provider.push(source.to_owned());
        }
    };
    let mut answered = Vec::new();
    for answer in answers {
        if let Said::Names(names) = &answer.said {
            answered.push(answer.source);
            for name in names {
                give(name, answer.source);
            }
        }
    }
    for before in held {
        for source in before
            .provider
            .iter()
            .filter(|source| !answered.contains(&source.as_str()))
        {
            give(&before.name, source);
        }
    }
    entries
}

/// A provider's text as one line. XML 1.0 has no form for a control character, and one makes the
/// whole file unreadable.
pub fn one_line(text: &str) -> String {
    let plain = text.replace(
        |letter: char| letter.is_control() || matches!(letter, '\u{fffe}' | '\u{ffff}'),
        " ",
    );
    plain.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// Whether a tag is missing because a program wrote the file again, and not because a person took
/// it out: the file then has no tag that the fact wrote from the same source. A media server can
/// write the keywords of TMDb by itself, so one of those says nothing about the ones of Wikidata.
/// Where a source gave one tag alone, a person who takes it out looks like such a program, and the
/// tag comes back.
fn rewritten(tags: &[String], entries: &[Keyword], missing: &Keyword) -> bool {
    let from_tmdb = |entry: &Keyword| entry.provider.has(crate::providers::tmdb::BLOCK.name);
    let written = entries.iter().filter(|entry| {
        !entry.removed && !entry.existing && from_tmdb(entry) == from_tmdb(missing)
    });
    let mut any = false;
    for entry in written {
        if tags.iter().any(|tag| equal(tag, &entry.name)) {
            return false;
        }
        any |= !entry.pending;
    }
    any
}

#[cfg(test)]
mod tests;
