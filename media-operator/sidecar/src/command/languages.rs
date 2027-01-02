//! Which code of a track names a language.
//!
//! The subtitle rule takes a track that names no language when no track is in a language
//! to read. Names of files carry other words of three letters, such as `web` in
//! `Movie.web.srt`, which `media_screen::language` can't tell from a code. So the sidecar
//! reads each tag with the whole list of ISO 639-3 in `languages.txt` first. The list also
//! has the codes that ISO withdrew, with the code that replaced each.

use media_screen::language;

/// Lines of `<the first two letters> <the third letters>` for the codes of three
/// letters, and of `<old code>=<new code>` for the withdrawn ones.
const LIST: &str = include_str!("languages.txt");

/// The base language of a tag in one form for each language, as
/// [`language::canonical`] gives it, and nothing for a word that is no code.
pub fn base(tag: &str) -> String {
    let base = language::canonical(tag);
    let replaced = LIST.lines().filter_map(|line| line.split_once('='));
    for (old, new) in replaced {
        if old == base {
            return new.to_string();
        }
    }
    if base.len() == 3 && !is_code(&base) {
        return String::new();
    }
    base
}

/// The tag itself when `media_screen::language` reads the same language from it, and the
/// base language otherwise. So a log line has the tag as the file or a person wrote it.
pub fn settled(tag: &str) -> String {
    let base = base(tag);
    match language::canonical(tag) == base {
        true => tag.to_string(),
        false => base,
    }
}

fn is_code(code: &str) -> bool {
    let (group, last) = code.split_at(2);
    LIST.lines()
        .filter_map(|line| line.split_once(' '))
        .any(|(letters, lasts)| letters == group && lasts.contains(last))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_word_that_is_no_code_names_no_language() {
        for (tag, language) in [
            ("web", ""),
            ("xyz", ""),
            ("und", ""),
            ("", ""),
            ("eng", "en"),
            ("en-US", "en"),
            ("ger", "de"),
            ("fil", "fil"),
            ("cmn", "cmn"),
        ] {
            assert_eq!(base(tag), language, "{tag}");
        }
    }

    #[test]
    fn a_tag_stays_as_it_is_written_when_the_language_is_clear() {
        for (tag, as_read) in [("en-US", "en-US"), ("iw", "he"), ("web", "")] {
            assert_eq!(settled(tag), as_read, "{tag}");
        }
    }

    #[test]
    fn a_withdrawn_code_is_the_language_that_has_a_new_one() {
        for (old, new) in [("iw", "heb"), ("in", "ind"), ("ji", "yid"), ("tl", "fil")] {
            assert_eq!(base(old), base(new), "{old}");
            assert!(!base(new).is_empty(), "{new}");
        }
    }
}
