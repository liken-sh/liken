//! How a line of the log names a work and a position.

use progress::position;

use super::item::Aliases;
use crate::opaque::hashed;

/// The providers whose id is the key of a folder or a name, which has the title.
const TITLED: [&str; 2] = ["path", "name"];

/// Returns the ids of a work in the order of the providers, and the numbers of an episode after
/// them. An id that has the title is its hash.
pub fn named(aliases: &Aliases, season: i64, episode: i64) -> String {
    let ids = aliases
        .iter()
        .map(|(provider, id)| match TITLED.contains(&provider.as_str()) {
            true => format!("{provider}:{}", hashed(id)),
            false => format!("{provider}:{id}"),
        });
    let numbers = (season != 0 || episode != 0).then(|| format!("s{season:02}e{episode:02}"));
    let parts: Vec<String> = ids.chain(numbers).collect();
    match parts.is_empty() {
        true => "a work with no ids".to_string(),
        false => parts.join(" "),
    }
}

/// Writes a position as the status of a Play has it.
pub fn at(seconds: i64) -> String {
    position::format(seconds)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn aliases(ids: &[(&str, &str)]) -> Aliases {
        ids.iter()
            .map(|(provider, id)| (provider.to_string(), id.to_string()))
            .collect()
    }

    #[test]
    fn a_work_has_its_ids_and_never_its_title() {
        assert_eq!(
            named(&aliases(&[("tmdb", "1101"), ("imdb", "tt9001101")]), 0, 0),
            "imdb:tt9001101 tmdb:1101"
        );
        assert_eq!(
            named(&aliases(&[("tmdb", "2100")]), 4, 11),
            "tmdb:2100 s04e11"
        );
        assert_eq!(named(&aliases(&[]), 0, 0), "a work with no ids");
        let hidden = named(&aliases(&[("name", "the-long-survey")]), 0, 0);
        assert!(
            hidden.starts_with("name:") && !hidden.contains("survey"),
            "{hidden}"
        );
    }
}
