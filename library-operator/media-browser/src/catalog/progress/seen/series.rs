// How far each person of an audience got in each series, as every series
// poster draws it. The rule runs over the same kept plays as the film rule
// beside it, and adds what the plays cannot say on their own: which
// episodes the catalog holds, so a share has a whole to be a share of.
//
// Each person's share of one episode is their furthest play of it after
// their latest clear of it, as a film's share is, so a person who finished
// an episode and started it again has still seen it. A play counts only
// where the catalog holds its episode, because a play of an episode that
// left the catalog would otherwise push a share past the whole.

use std::collections::{BTreeMap, BTreeSet, HashMap};

use super::{SERIES, Seen, Work, furthest, since_clear};
use crate::catalog::Progress;

/// One episode of a series, as its aired season and episode numbers.
pub type Episode = (i64, i64);

/// The episodes the catalog holds of each series, keyed by the series'
/// library and id.
pub type HeldEpisodes = HashMap<Work, BTreeSet<Episode>>;

/// The reach of every series an audience has a counted play of, shared,
/// because a source keeps the answer and hands it to every screen that
/// reads it.
pub type SeriesReaches = std::sync::Arc<HashMap<Work, SeriesReach>>;

/// How far each person of an audience got in one series, episode by
/// episode, and the episodes the catalog holds of it.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct SeriesReach {
    /// Each person of the audience with a counted play of the series, in
    /// the audience's order, and their share of each held episode they
    /// played. An empty audience has one entry with an empty name, for the
    /// plays that name nobody.
    pub people: Vec<(String, BTreeMap<Episode, f32>)>,
    /// Every episode the catalog holds of the series, specials included.
    pub held: BTreeSet<Episode>,
}

// Whether an episode counts toward a series poster and toward finishing:
// any held episode but the specials of season 0 and an unnumbered one.
// Specials are often extras that someone who saw every episode never
// watched, so counting them would keep a finished show from reading as
// finished.
fn counted((season, episode): Episode) -> bool {
    season > 0 && episode > 0
}

impl SeriesReach {
    /// The share the poster draws: over the held episodes that count, the
    /// least of every person's share. Nothing where a person of the
    /// audience has no counted play, where no counted episode is held, or
    /// where the share is 0.
    pub fn shared(&self, audience: &[String]) -> Option<f32> {
        self.share_over(audience, counted)
    }

    /// The share of the held episodes that `covers` accepts, by the rule of
    /// [`shared`](Self::shared). A franchise member covers a run of the
    /// series, which can be a special.
    pub fn share_over(&self, audience: &[String], covers: impl Fn(Episode) -> bool) -> Option<f32> {
        let inside: Vec<Episode> = self.held.iter().copied().filter(|at| covers(*at)).collect();
        if inside.is_empty() || self.people.len() < audience.len().max(1) {
            return None;
        }
        let least = self
            .people
            .iter()
            .map(|(_, shares)| {
                let reached: f32 = inside.iter().filter_map(|at| shares.get(at)).sum();
                reached / inside.len() as f32
            })
            .reduce(f32::min)?;
        (least > 0.0).then_some(least)
    }

    /// Whether this person finished every held episode that counts. A
    /// series that holds no such episode is finished by nobody.
    pub fn finished(&self, person: &str) -> bool {
        let Some((_, shares)) = self.people.iter().find(|(name, _)| name == person) else {
            return false;
        };
        let mut episodes = self
            .held
            .iter()
            .copied()
            .filter(|at| counted(*at))
            .peekable();
        episodes.peek().is_some()
            && episodes.all(|at| shares.get(&at).is_some_and(|share| *share >= 1.0))
    }

    /// The names of the people with a counted play of the series, in the
    /// audience's order.
    pub fn names(&self) -> Vec<String> {
        self.names_over(|_| true)
    }

    /// The names of the people with a counted play of an episode that
    /// `covers` accepts, in the audience's order.
    pub fn names_over(&self, covers: impl Fn(Episode) -> bool) -> Vec<String> {
        self.people
            .iter()
            .filter(|(_, shares)| shares.keys().any(|at| covers(*at)))
            .map(|(name, _)| name.clone())
            .collect()
    }
}

/// The reach of every series any person of the audience has a counted play
/// of, across every library. `held` holds the episodes of each series the
/// plays name, as [`named`] lists them.
pub fn series(seen: &[Seen], held: &HeldEpisodes, people: &[String]) -> HashMap<Work, SeriesReach> {
    let nobody = [String::new()];
    let audience: &[String] = match people.is_empty() {
        true => &nobody,
        false => people,
    };
    // Every counted play of each series, for each person of the audience,
    // by episode.
    type Plays<'a> = Vec<BTreeMap<Episode, Vec<&'a Progress>>>;
    let mut plays: HashMap<Work, Plays> = HashMap::new();
    for play in seen
        .iter()
        .filter(|play| play.resume.kind == SERIES && play.includes_any(people))
    {
        let work = (play.resume.library.clone(), play.resume.id.clone());
        let at = (play.resume.progress.season, play.resume.progress.episode);
        if !held
            .get(&work)
            .is_some_and(|episodes| episodes.contains(&at))
        {
            continue;
        }
        let kept = plays
            .entry(work)
            .or_insert_with(|| vec![BTreeMap::new(); audience.len()]);
        for (index, person) in audience.iter().enumerate() {
            if people.is_empty() || play.names(person) {
                kept[index]
                    .entry(at)
                    .or_default()
                    .push(&play.resume.progress);
            }
        }
    }
    plays
        .into_iter()
        .filter_map(|(work, kept)| {
            let people: Vec<(String, BTreeMap<Episode, f32>)> = audience
                .iter()
                .zip(kept)
                .map(|(person, episodes)| (person.clone(), shares(episodes)))
                .filter(|(_, shares)| !shares.is_empty())
                .collect();
            let held = held.get(&work).cloned().unwrap_or_default();
            (!people.is_empty()).then_some((work, SeriesReach { people, held }))
        })
        .collect()
}

// One person's share of each episode they played, from their plays after
// their latest clear of that episode. An episode whose every play was
// cleared is left out.
fn shares(episodes: BTreeMap<Episode, Vec<&Progress>>) -> BTreeMap<Episode, f32> {
    episodes
        .into_iter()
        .filter_map(|(at, plays)| Some((at, furthest(&since_clear(&plays))?)))
        .collect()
}

/// Every series the plays name, by library and id, which are the series
/// whose held episodes [`series`] needs.
pub fn named(seen: &[Seen]) -> BTreeSet<Work> {
    seen.iter()
        .filter(|play| play.resume.kind == SERIES)
        .map(|play| (play.resume.library.clone(), play.resume.id.clone()))
        .collect()
}

#[cfg(test)]
mod tests;
