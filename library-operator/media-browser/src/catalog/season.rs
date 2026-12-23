// The seasons of the year a home page has a strip for, as the operator
// writes them into the browser's environment, and the one season a day
// falls in. What belongs to a season is in the catalog, as a theme.

use serde_json::Value;

use super::draw::Date;
use super::query::{Query, SeasonSort};
use super::recency::FLOOR;
use super::theme::Held;

/// The variable library-operator writes the seasons into, as a JSON list.
/// It is absent where the household turned the seasons off.
pub const VARIABLE: &str = "LIBRARY_SEASONS";

/// One season: the theme its titles carry, and its first and last day, each
/// as `MM-DD` and both in the season. A season whose first day is after its
/// last crosses the new year.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Season {
    pub theme: String,
    pub from: String,
    pub to: String,
}

/// The seasons the variable names. Text that is not a list names none, and
/// an entry that lacks a theme or a day is left out alone.
pub fn parse(json: &str) -> Vec<Season> {
    let Ok(Value::Array(entries)) = serde_json::from_str(json) else {
        if !json.trim().is_empty() {
            eprintln!("media-browser: {VARIABLE} is not a JSON list, so no season has a strip");
        }
        return Vec::new();
    };
    entries.iter().filter_map(Season::of).collect()
}

impl Season {
    fn of(entry: &Value) -> Option<Self> {
        let word = |key: &str| entry[key].as_str().unwrap_or_default().to_string();
        let season = Self {
            theme: word("theme"),
            from: word("from"),
            to: word("to"),
        };
        let whole = !season.theme.is_empty() && in_leap_year(&season.from).is_some();
        (whole && in_leap_year(&season.to).is_some()).then_some(season)
    }

    // Whether the season holds this day. Two days of one form compare as
    // text, so February 29 is a bound like any other.
    fn holds(&self, today: Date) -> bool {
        let day = format!("{:02}-{:02}", today.month, today.day);
        match self.from <= self.to {
            true => self.from <= day && day <= self.to,
            false => day >= self.from || day <= self.to,
        }
    }

    // How many days the season lasts past its first, counted in a leap year.
    fn length(&self) -> i64 {
        const DAY: i64 = 86_400;
        let day = |text: &str| in_leap_year(text).unwrap_or_default() / DAY;
        (day(&self.to) - day(&self.from)).rem_euclid(366)
    }
}

// The seconds of a `MM-DD` in a leap year, which holds every day a season
// may name, or nothing where the text is no such day.
fn in_leap_year(day: &str) -> Option<i64> {
    let seconds = super::recency::date_seconds(&format!("2000-{day}"))?;
    (Date::from_seconds(seconds).iso() == format!("2000-{day}")).then_some(seconds)
}

/// The strips of the season this day falls in: its titles, then its
/// episodes, each only where the catalog holds enough for a strip. Where
/// two seasons hold the day, the shorter one has the strips, because a week
/// in February says more about the day than a whole winter. A season with
/// too few titles for either strip gives way to the next.
pub fn strips(seasons: &[Season], held: &[Held], today: Date) -> Vec<Query> {
    let mut current: Vec<&Season> = seasons
        .iter()
        .filter(|season| season.holds(today))
        .collect();
    current.sort_by_key(|season| season.length());
    current
        .into_iter()
        .filter_map(|season| held.iter().find(|held| *held.theme.slug == *season.theme))
        .map(|held| shown(held, today))
        .find(|queries| !queries.is_empty())
        .unwrap_or_default()
}

fn shown(held: &Held, today: Date) -> Vec<Query> {
    let titles = Query::Season {
        theme: held.theme.clone(),
        sort: SeasonSort::Picked(today),
    };
    let episodes = Query::SeasonEpisodes {
        theme: held.theme.clone(),
        picked: Some(today),
    };
    [(titles, held.titles), (episodes, held.episodes)]
        .into_iter()
        .filter(|(_, count)| *count >= FLOOR as u64)
        .map(|(query, _)| query)
        .collect()
}

#[cfg(test)]
mod tests;
