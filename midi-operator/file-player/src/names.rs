use std::collections::{BTreeSet, HashMap, HashSet};

use unicode_properties::{GeneralCategory, GeneralCategoryGroup, UnicodeGeneralCategory};

/// The limit of spec.pattern, in bytes.
const LONGEST_NAME: usize = 63;

/// Returns the directory and the name in a path. The directory is "" without one.
fn split(file: &str) -> (&str, &str) {
    file.rsplit_once('/').unwrap_or(("", file))
}

/// Puts the files of one directory together, and the ones in none first.
pub fn place_of(file: &str) -> (&str, &str) {
    (split(file).0.trim_matches('.'), file)
}

pub fn folder_of(file: &str) -> String {
    slug(split(split(file).0).1)
}

/// Returns the name of each file. It comes from the files alone, also those that can't
/// play, and not from which came first. So two Sequencers with the same files have the
/// same names, and so has the next pod. A name that files in several folders have gets the
/// folder into it.
pub fn names_of(files: &[&str]) -> Vec<String> {
    let plain: Vec<String> = files
        .iter()
        .map(|file| {
            let name = split(file).1;
            let name = slug(name.rsplit_once('.').map_or(name, |(name, _)| name));
            if name.is_empty() { "song".into() } else { name }
        })
        .collect();
    let mut folders: HashMap<&str, BTreeSet<String>> = HashMap::new();
    for (file, name) in files.iter().zip(&plain) {
        folders.entry(name).or_default().insert(folder_of(file));
    }
    let mut taken = HashSet::new();
    let mut names = Vec::with_capacity(files.len());
    for (file, name) in files.iter().zip(&plain) {
        let folder = folder_of(file);
        let full = if !folder.is_empty() && folders[name.as_str()].len() > 1 {
            // A long folder leaves room for the name.
            let folder = cut_to(&folder, LONGEST_NAME / 2).trim_end_matches('-');
            cut_to(&format!("{folder}-{name}"), LONGEST_NAME)
                .trim_end_matches('-')
                .to_owned()
        } else {
            name.clone()
        };
        let free = free_name(full, &taken);
        taken.insert(free.clone());
        names.push(free);
    }
    names
}

/// Adds a number to a name that another file has.
fn free_name(name: String, taken: &HashSet<String>) -> String {
    if !taken.contains(&name) {
        return name;
    }
    let numbered = |number: usize| {
        let end = format!("-{number}");
        cut_to(&name, LONGEST_NAME - end.len())
            .trim_end_matches('-')
            .to_owned()
            + &end
    };
    (2..)
        .map(numbered)
        .find(|free| !taken.contains(free))
        .unwrap_or_default()
}

/// Reports whether the name of a file, or of a folder, says that it's drums. A song about a
/// drummer isn't.
pub fn says_drums(file: &str) -> bool {
    slug(&file.replace('/', " "))
        .split('-')
        .any(|word| word.starts_with("drum") && !word.starts_with("drummer"))
}

/// Makes a name that is easy to type: letters and digits, with a hyphen for anything
/// between them. The page shows the hyphens as spaces.
pub fn slug(name: &str) -> String {
    let mut made = String::new();
    let mut gap = false;
    for letter in name.chars().flat_map(char::to_lowercase) {
        let category = letter.general_category();
        if category == GeneralCategory::NonspacingMark
            || matches!(letter, '\'' | '’' | char::REPLACEMENT_CHARACTER)
        {
            continue; // The accent of a letter can be a sign of its own.
        }
        let is_letter = letter.general_category_group() == GeneralCategoryGroup::Letter;
        if is_letter || category == GeneralCategory::DecimalNumber {
            if gap && !made.is_empty() {
                made.push('-');
            }
            gap = false;
            made.push(letter);
        } else {
            gap = true;
        }
    }
    cut_to(&made, LONGEST_NAME).trim_end_matches('-').to_owned()
}

/// Cuts a text between two letters.
pub fn cut_to(text: &str, length: usize) -> &str {
    &text[..text.floor_char_boundary(length)]
}
