//! One name for each genre. TMDb writes "Science Fiction", OMDb "Sci-Fi", and
//! TVmaze "Science-Fiction", and TMDb joins two genres of a series in one name.

use crate::case;

// A name that is not here is a genre of its own.
fn names(genre: &str) -> Option<&'static [&'static str]> {
    Some(match case::lower(genre).as_str() {
        "sci-fi" | "science-fiction" | "science fiction" => &["Science Fiction"],
        "sci-fi & fantasy" => &["Science Fiction", "Fantasy"],
        "action & adventure" => &["Action", "Adventure"],
        "war & politics" => &["War", "Politics"],
        "sport" | "sports" => &["Sports"],
        "talk" | "talk show" => &["Talk Show"],
        _ => return None,
    })
}

/// The genres by their one name, each once, in the order where they first
/// appear. The first one is the main genre of the title.
pub fn canonical_genres<S: AsRef<str>>(genres: &[S]) -> Vec<String> {
    let mut held: Vec<String> = Vec::new();
    for genre in genres {
        let genre = genre.as_ref().trim();
        if genre.is_empty() {
            continue;
        }
        for name in names(genre).unwrap_or(&[genre]) {
            if !held.iter().any(|held| case::equal(held, name)) {
                held.push((*name).to_owned());
            }
        }
    }
    held
}

#[cfg(test)]
mod tests {
    use super::canonical_genres;

    #[test]
    fn each_genre_has_one_name_and_one_place() {
        let genres = [
            " Drama ",
            "Sci-Fi & Fantasy",
            "",
            "SCIENCE-FICTION",
            "drama",
            "Talk",
        ];
        assert_eq!(
            canonical_genres(&genres),
            ["Drama", "Science Fiction", "Fantasy", "Talk Show"]
        );
    }
}
