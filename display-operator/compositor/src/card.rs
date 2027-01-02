//! The graphics card that the pod's claim gives it.

use std::path::Path;

/// Returns the name of the card, such as `card1`. The process reads the directory and takes no
/// device path from its configuration, because the kernel renumbers the cards across a boot.
pub fn claimed(directory: &Path) -> Result<String, String> {
    let entries = std::fs::read_dir(directory).and_then(Iterator::collect::<Result<Vec<_>, _>>);
    let entries = entries.map_err(|error| format!("reading {}: {error}", directory.display()))?;
    let mut cards: Vec<String> = entries
        .iter()
        .filter_map(|entry| entry.file_name().into_string().ok())
        .filter(|name| name.starts_with("card"))
        .collect();
    cards.sort();
    match cards.as_slice() {
        [card] => Ok(card.clone()),
        [] => Err(format!(
            "no card node in {}, so this pod has no claim for a display device",
            directory.display()
        )),
        several => Err(format!(
            "this pod holds {} card nodes ([{}]), and one compositor drives one card",
            several.len(),
            several.join(" ")
        )),
    }
}
