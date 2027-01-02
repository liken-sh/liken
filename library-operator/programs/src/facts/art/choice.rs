//! Which of the pictures of a provider a title gets.

/// One picture that a provider has.
#[derive(Clone, Debug, PartialEq)]
pub struct Candidate {
    pub address: String,
    /// The language of its text, and empty for a picture without text.
    pub language: String,
    /// The score of TMDb, or the likes of Fanart.tv. It compares the pictures of one provider only.
    pub votes: f64,
}

/// The picture with the most votes in the first of the languages that has one, or of all of them.
/// Of two with the same votes, the provider's first one is chosen.
pub fn chosen<'a>(candidates: &'a [Candidate], languages: [&str; 2]) -> Option<&'a Candidate> {
    let best = |language: Option<&str>| {
        let fits = |one: &&Candidate| {
            !one.address.is_empty() && language.is_none_or(|wanted| one.language == wanted)
        };
        candidates
            .iter()
            .filter(fits)
            .reduce(|best, one| if one.votes > best.votes { one } else { best })
    };
    languages
        .iter()
        .find_map(|language| best(Some(language)))
        .or_else(|| best(None))
}
