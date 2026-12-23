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

/// One season: the theme its titles carry, and its first and last day, both
/// in the season. A season whose first day is after its last crosses the new
/// year.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Season {
    pub theme: String,
    pub from: Day,
    pub to: Day,
}

/// One end of a season: the same `MM-DD` every year, or a count of days from
/// a holiday that moves. The holiday is found in the year of the day that a
/// page draws, so a screen that runs across the new year needs no new list.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Day {
    Fixed(String),
    From(Holiday, i64),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Holiday {
    Thanksgiving,
    Easter,
}

impl Day {
    fn parse(text: &str) -> Option<Self> {
        if in_leap_year(text).is_some() {
            return Some(Self::Fixed(text.into()));
        }
        let (name, days) = text.split_at(text.find(['+', '-']).unwrap_or(text.len()));
        let (holiday, most) = match name {
            "thanksgiving" => (Holiday::Thanksgiving, 30),
            "easter" => (Holiday::Easter, 60),
            _ => return None,
        };
        let days = match days {
            "" => 0,
            signed => signed.parse::<i64>().ok()?,
        };
        (days.abs() <= most).then_some(Self::From(holiday, days))
    }

    // The day in one year, as MM-DD. The bounds in `parse` keep a day that
    // counts from a holiday inside the holiday's year.
    fn in_year(&self, year: i64) -> String {
        match self {
            Self::Fixed(day) => day.clone(),
            Self::From(holiday, days) => {
                let date = Date::from_seconds(holiday.date(year).seconds() + days * DAY);
                format!("{:02}-{:02}", date.month, date.day)
            }
        }
    }
}

impl Holiday {
    fn date(self, year: i64) -> Date {
        match self {
            Self::Thanksgiving => thanksgiving(year),
            Self::Easter => easter(year),
        }
    }
}

// The fourth Thursday of November, as the United States keeps it.
fn thanksgiving(year: i64) -> Date {
    let first = Date {
        year,
        month: 11,
        day: 1,
    };
    // January 1, 1970 was a Thursday.
    let past_thursday = (first.seconds() / DAY).rem_euclid(7);
    let first_thursday = (7 - past_thursday) % 7;
    Date::from_seconds(first.seconds() + (first_thursday + 21) * DAY)
}

// Easter Sunday of the Western churches, by the Gregorian computus that Meeus,
// Jones, and Butcher published.
fn easter(year: i64) -> Date {
    let golden = year % 19;
    let (century, past) = (year / 100, year % 100);
    let correction = (century - (century + 8) / 25 + 1) / 3;
    let epact = (19 * golden + century - century / 4 - correction + 15) % 30;
    let weekday = (32 + 2 * (century % 4) + 2 * (past / 4) - epact - past % 4) % 7;
    let late = (golden + 11 * epact + 22 * weekday) / 451;
    let days = epact + weekday - 7 * late + 114;
    Date {
        year,
        month: (days / 31) as u8,
        day: (days % 31 + 1) as u8,
    }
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
        let word = |key: &str| entry[key].as_str().unwrap_or_default();
        let theme = word("theme");
        if theme.is_empty() {
            return None;
        }
        Some(Self {
            theme: theme.into(),
            from: Day::parse(word("from"))?,
            to: Day::parse(word("to"))?,
        })
    }

    // Whether the season holds this day. Two days of one form compare as
    // text, so February 29 is a bound like any other.
    fn holds(&self, today: Date) -> bool {
        if self.moves() && self.length(today.year) > LONGEST_MOVING {
            return false;
        }
        let day = format!("{:02}-{:02}", today.month, today.day);
        let (from, to) = (self.from.in_year(today.year), self.to.in_year(today.year));
        match from <= to {
            true => from <= day && day <= to,
            false => day >= from || day <= to,
        }
    }

    fn moves(&self) -> bool {
        [&self.from, &self.to]
            .into_iter()
            .any(|day| matches!(day, Day::From(..)))
    }

    // How many days the season lasts past its first, counted in a leap year.
    fn length(&self, year: i64) -> i64 {
        let day = |end: &Day| in_leap_year(&end.in_year(year)).unwrap_or_default() / DAY;
        (day(&self.to) - day(&self.from)).rem_euclid(366)
    }
}

// The most days that a season with a moving end lasts. A holiday can move past
// the other end, as Thanksgiving does in a season from November 25 to
// Thanksgiving. The two ends then read as a season across the new year that
// lasts almost all of it, where the season has no day at all. Easter moves by
// at most 34 days and Thanksgiving by 6, so ends that crossed this way are
// more than 330 days apart.
const LONGEST_MOVING: i64 = 320;

const DAY: i64 = 86_400;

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
    current.sort_by_key(|season| season.length(today.year));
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
