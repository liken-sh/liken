//! What the read of a film and of a series share.

use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;

use nfo::case::lower;

use super::reading::Reading;
use crate::catalog::items::CastMember;
use crate::letters::{is_digit, is_letter};
use crate::themes::score::Tag;

/// The ids of a title: those in its `.nfo` file, and then those in the name of its folder.
pub(super) fn with_ids_of_the_name(
    mut ids: nfo::Ids,
    by_name: BTreeMap<String, String>,
) -> nfo::Ids {
    for (provider, id) in by_name {
        ids.entry(provider).or_insert(id);
    }
    ids
}

/// The release of a title that only has the year in its name.
pub(super) fn released_in(year: i64) -> String {
    if year > 0 {
        year.to_string()
    } else {
        String::new()
    }
}

pub(super) fn tags(names: &[String]) -> Vec<Tag> {
    let names = names
        .iter()
        .map(|name| name.trim())
        .filter(|name| !name.is_empty());
    names
        .map(|name| Tag {
            name: name.to_owned(),
            class: false,
        })
        .collect()
}

pub(super) fn cast(members: Vec<nfo::CastMember>) -> Vec<CastMember> {
    members
        .into_iter()
        .map(|member| CastMember {
            name: member.name,
            role: member.role,
        })
        .collect()
}

/// The ratings that JSON can hold. A file can say `inf`.
pub(super) fn ratings(mut ratings: nfo::Ratings) -> nfo::Ratings {
    ratings.retain(|_, value| value.is_finite());
    ratings
}

/// Whether the `.nfo` file has no answer of any fact. That is also so where there is no file.
pub(super) fn holds_no_answer(facts: &str, document: Option<&[u8]>) -> bool {
    facts.is_empty() && document.is_none_or(nfo::holds_no_fact)
}

/// The other titles that lead a search to this one. Two titles that differ in no letter and no digit
/// match the same searches, so the second adds nothing.
pub(super) fn other_titles(titles: Vec<String>, title: &str) -> Vec<String> {
    let key = |title: &str| {
        lower(
            &title
                .chars()
                .filter(|letter| is_letter(*letter) || is_digit(*letter))
                .collect::<String>(),
        )
    };
    let mut said = BTreeSet::from([String::new(), key(title)]);
    titles
        .into_iter()
        .filter(|title| said.insert(key(title)))
        .collect()
}

impl Reading<'_> {
    pub(super) fn count_title(&mut self, folder: &Path, is_identified: bool) {
        self.rows.titles += 1;
        if !is_identified {
            self.rows.unidentified.push(self.folders.relative(folder));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn another_title_has_to_match_another_search() {
        let titles = [
            "The Long Survey!",
            "",
            "- -",
            "Die lange Vermessung",
            "DIE LANGE: VERMESSUNG",
            "東京の夜",
        ];
        let others = other_titles(titles.map(str::to_owned).to_vec(), "the long survey");
        assert_eq!(others, ["Die lange Vermessung", "東京の夜"]);
    }
}
