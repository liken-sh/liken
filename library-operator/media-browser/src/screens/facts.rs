// The words a screen makes of an item's columns: the year out of a
// release, the runtime out of a duration, and the one line those join
// into. Every function here is pure over the columns, so a screen builds
// its lines once at a read, and the tests need no window.

use crate::catalog::franchise::SERIES;

pub mod rating;

// The separator between two facts on one line.
pub const BETWEEN: &str = " · ";

/// The same dot with hair spaces around it, for a line that is a few pixels
/// too wide for its band.
pub const CLOSER: &str = "\u{200a}·\u{200a}";

// The dot between the numbers of a season and an episode. Its spaces do not
// break, and it is not the separator of two facts, so the numbers are one fact
// and a short band leaves out both or neither.
const TIED: &str = "\u{a0}·\u{a0}";

/// The numbers of an episode as one fact, such as `S01 · E05`.
pub fn numbered(season: i64, episode: i64) -> String {
    format!("S{season:02}{TIED}E{episode:02}")
}

/// A line with less space around each of its dots.
pub fn closer(line: &str) -> String {
    line.replace(BETWEEN, CLOSER).replace(TIED, CLOSER)
}

/// The word a card reads a kind as. The catalog's series library and a
/// franchise file's series entry carry the same kind word; everything
/// else a card draws is a film.
pub fn kind_word(kind: &str) -> &'static str {
    match kind == SERIES {
        true => "Series",
        false => "Film",
    }
}

/// The year: the first four digits of a `released` column. A column that
/// holds neither a year nor a date answers nothing, which leaves the
/// year out of the line.
pub fn year(released: &str) -> &str {
    match released.get(..4) {
        Some(digits) if digits.chars().all(|digit| digit.is_ascii_digit()) => digits,
        _ => "",
    }
}

/// One date spelling for the whole browser: `September 22, 2004`,
/// `March 2027`, `2027`, by the precision the ISO value holds. A date
/// inside the months ahead a person reads as soon drops its year,
/// because the month and the day are what that person waits for. Every
/// date at or before today keeps its year, and a value that holds no
/// date reads as nothing.
pub fn date_worded(released: &str, today: &str) -> String {
    let year = year(released);
    if year.is_empty() {
        return String::new();
    }
    let mut parts = released
        .split('-')
        .skip(1)
        .map(|part| part.parse::<usize>().ok());
    let month = parts
        .next()
        .flatten()
        .filter(|month| (1..=12).contains(month));
    let day = parts.next().flatten().filter(|day| (1..=31).contains(day));
    let near = near(released, today);
    match (month, day) {
        (Some(month), Some(day)) => match near {
            true => format!("{} {day}", MONTHS[month - 1]),
            false => format!("{} {day}, {year}", MONTHS[month - 1]),
        },
        (Some(month), None) => match near {
            true => MONTHS[month - 1].to_string(),
            false => format!("{} {year}", MONTHS[month - 1]),
        },
        _ => year.to_string(),
    }
}

// How many calendar months ahead of today a date drops its year.
const NEAR_MONTHS: i64 = 9;

// Whether a date stands after today and no further ahead than the
// months a date drops its year inside.
fn near(released: &str, today: &str) -> bool {
    let today = parted(today);
    let released = parted(released);
    released > today && released <= horizon(today)
}

// Today, moved ahead by the months a near date runs to. A day the month
// it lands in does not hold stands past every date of that month, which
// is the answer the comparison wants.
fn horizon(today: (i64, i64, i64)) -> (i64, i64, i64) {
    let (year, month, day) = today;
    match month + NEAR_MONTHS > 12 {
        true => (year + 1, month + NEAR_MONTHS - 12, day),
        false => (year, month + NEAR_MONTHS, day),
    }
}

// The year, the month, and the day of an ISO value as numbers, with a
// part the value leaves out as zero, so two dates of different precision
// compare.
fn parted(iso: &str) -> (i64, i64, i64) {
    let mut parts = iso
        .split('-')
        .map(|part| part.parse::<i64>().unwrap_or_default());
    (
        parts.next().unwrap_or_default(),
        parts.next().unwrap_or_default(),
        parts.next().unwrap_or_default(),
    )
}

/// One count of one thing, spelled once for every screen: the count with
/// a comma every three digits, and the noun in the singular where the
/// count is one. `nouns` is the plural, the word the catalog's own
/// columns carry.
pub fn counted(count: i64, nouns: &str) -> String {
    let noun = match count {
        1 => singular(nouns),
        _ => nouns,
    };
    format!("{} {noun}", thousands(count))
}

// A noun that ends in "series" reads the same either way; every other
// noun a count carries drops its "s".
fn singular(nouns: &str) -> &str {
    match nouns.ends_with("series") {
        true => nouns,
        false => nouns.strip_suffix('s').unwrap_or(nouns),
    }
}

// A count as a person reads it, with a comma every three digits from
// the right.
fn thousands(count: i64) -> String {
    let digits = count.to_string();
    let mut read = String::with_capacity(digits.len() + digits.len() / 3);
    for (place, digit) in digits.char_indices() {
        if place > 0 && (digits.len() - place).is_multiple_of(3) {
            read.push(',');
        }
        read.push(digit);
    }
    read
}

const MONTHS: [&str; 12] = [
    "January",
    "February",
    "March",
    "April",
    "May",
    "June",
    "July",
    "August",
    "September",
    "October",
    "November",
    "December",
];

/// A month as a person reads it, with its year: "March 2026". `month`
/// counts from one.
pub fn month_year(year: i64, month: u8) -> String {
    let name = MONTHS[usize::from(month.clamp(1, 12)) - 1];
    format!("{name} {year}")
}

/// A duration in seconds as hours and minutes, or nothing where the
/// catalog holds none.
pub fn runtime(seconds: i64) -> String {
    let minutes = seconds / 60;
    if minutes <= 0 {
        return String::new();
    }
    match (minutes / 60, minutes % 60) {
        (0, minutes) => format!("{minutes}m"),
        (hours, 0) => format!("{hours}h"),
        (hours, minutes) => format!("{hours}h {minutes}m"),
    }
}

/// The columns of one work that its facts line reads. A field the catalog
/// does not hold is empty or zero, and the line leaves its fact out.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Work<'a> {
    /// The release as the catalog stores it, a year or a date.
    pub released: &'a str,
    /// A series' season count, and zero for a film.
    pub seasons: i64,
    /// The running time in seconds.
    pub duration: i64,
    /// The content rating as the .nfo file spells it, which the line draws
    /// through [`rating::canonical`]. A strip of one set's films passes
    /// none, because every member of a set carries much the same rating.
    /// The line reads a work with seasons as a series, so a series whose
    /// episodes have not landed draws its rating as a film's would.
    pub rating: &'a str,
}

/// How a work's facts line spells its release.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Released<'a> {
    /// The year alone, which a card has room for.
    Year,
    /// The whole date, worded against this day, which a page has room
    /// for.
    On(&'a str),
}

/// The facts of one work, each a whole fact, in the one order every card
/// and page reads them: the release, a series' season count, the
/// runtime, and the content rating.
pub fn work_facts(work: &Work, released: Released) -> Vec<String> {
    let when = match released {
        Released::Year => year(work.released).to_string(),
        Released::On(today) => date_worded(work.released, today),
    };
    let seasons = match work.seasons {
        0 => String::new(),
        count => counted(count, "seasons"),
    };
    [
        when,
        seasons,
        runtime(work.duration),
        rating::canonical(work.rating, work.seasons > 0),
    ]
    .into_iter()
    .filter(|fact| !fact.is_empty())
    .collect()
}

/// The facts line of one work: [`work_facts`] joined. Every card and page
/// that states a work's release, length, and rating spells it here, so
/// the line reads the same on a wall, a strip, the banner, and a page.
pub fn work_line(work: &Work, released: Released) -> String {
    let facts = work_facts(work, released);
    let parts: Vec<&str> = facts.iter().map(String::as_str).collect();
    joined(&parts)
}

/// The facts that are present, joined into one line. A fact the row does
/// not carry leaves no gap and no separator behind.
pub fn joined(parts: &[&str]) -> String {
    Line::of(parts).words
}

/// One line of facts, with the end of each whole fact recorded, so a band
/// that cannot hold the whole line draws whole facts and never a dangling
/// separator.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Line {
    words: String,
    // Where each run of whole facts ends, in bytes.
    cuts: Vec<usize>,
}

impl Line {
    /// The facts that are present, joined, with a cut after each one.
    pub fn of(parts: &[&str]) -> Self {
        let mut words = String::new();
        let mut cuts = Vec::new();
        for part in parts.iter().filter(|part| !part.is_empty()) {
            if !words.is_empty() {
                words.push_str(BETWEEN);
            }
            words.push_str(part);
            cuts.push(words.len());
        }
        Self { words, cuts }
    }

    /// The whole line, every fact it holds.
    pub fn words(&self) -> &str {
        &self.words
    }

    /// The longest run of whole facts that `fits`, dropping facts from the
    /// end. The first fact is the floor, and the band cuts it where even
    /// that is longer.
    pub fn fitting(&self, fits: impl Fn(&str) -> bool) -> &str {
        let runs = self.cuts.iter().map(|cut| &self.words[..*cut]);
        let first = runs.clone().next().unwrap_or_default();
        runs.rev().find(|run| fits(run)).unwrap_or(first)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // A film of 1h 37m rated PG, released on this date.
    fn film() -> Work<'static> {
        Work {
            released: "1973-06-27",
            seasons: 0,
            duration: 5_820,
            rating: "PG",
        }
    }

    #[test]
    fn a_month_reads_its_name_and_its_year() {
        assert_eq!(month_year(2026, 3), "March 2026");
        assert_eq!(month_year(2025, 12), "December 2025");
    }

    #[test]
    fn every_work_reads_its_facts_in_one_order() {
        let series = Work {
            released: "1997-08-13",
            seasons: 29,
            duration: 0,
            rating: "TV-MA",
        };
        let one = Work {
            seasons: 1,
            ..series
        };
        let cases = [
            (film(), Released::Year, "1973 · 1h 37m · PG"),
            (film(), Released::On(TODAY), "June 27, 1973 · 1h 37m · PG"),
            (series, Released::Year, "1997 · 29 seasons · TV-MA"),
            (one, Released::Year, "1997 · 1 season · TV-MA"),
            (
                Work {
                    rating: "",
                    ..film()
                },
                Released::Year,
                "1973 · 1h 37m",
            ),
            (Work::default(), Released::Year, ""),
        ];
        for (work, released, want) in cases {
            assert_eq!(work_line(&work, released), want, "{want}");
        }
    }

    #[test]
    fn a_works_rating_draws_in_its_one_form() {
        let series = Work {
            released: "2024-06-04",
            seasons: 1,
            duration: 0,
            rating: "14",
        };
        let cases = [
            (series, "2024 · 1 season · TV-14"),
            (
                Work {
                    rating: "Not Rated",
                    ..film()
                },
                "1973 · 1h 37m",
            ),
            (
                Work {
                    rating: "Rated PG",
                    ..film()
                },
                "1973 · 1h 37m · PG",
            ),
        ];
        for (work, want) in cases {
            assert_eq!(work_line(&work, Released::Year), want, "{want}");
        }
    }

    #[test]
    fn a_line_led_by_a_name_cuts_the_works_facts_whole() {
        let facts = work_facts(&film(), Released::Year);
        let mut parts = vec!["Live and Let Die"];
        parts.extend(facts.iter().map(String::as_str));
        let line = Line::of(&parts);
        assert_eq!(line.words(), "Live and Let Die · 1973 · 1h 37m · PG");
        assert_eq!(
            line.fitting(|run| run.len() <= 30),
            "Live and Let Die · 1973"
        );
    }

    #[test]
    fn a_series_reads_as_a_series_and_every_other_kind_as_a_film() {
        assert_eq!(kind_word("series"), "Series");
        assert_eq!(kind_word("movies"), "Film");
        assert_eq!(kind_word("movie"), "Film");
        assert_eq!(kind_word(""), "Film");
    }

    // The day every date in these tests is read on.
    const TODAY: &str = "2026-09-05";

    #[test]
    fn a_date_reads_in_full_and_a_year_reads_alone() {
        let cases = [
            ("2004-09-22", "September 22, 2004"),
            ("1999-03-31", "March 31, 1999"),
            ("2004", "2004"),
            ("2004-13-01", "2004"),
            ("2004-09", "September 2004"),
            ("soon", ""),
            ("", ""),
        ];
        for (released, want) in cases {
            assert_eq!(date_worded(released, TODAY), want, "{released}");
        }
    }

    #[test]
    fn a_date_that_is_not_one_reads_as_the_year_it_holds() {
        let cases = [
            ("2027-13", "2027"),
            ("2027-xx-01", "2027"),
            ("2027-00", "2027"),
            ("", ""),
        ];
        for (released, want) in cases {
            assert_eq!(date_worded(released, TODAY), want, "{released}");
        }
    }

    #[test]
    fn a_date_inside_the_nine_months_ahead_drops_its_year() {
        let cases = [
            ("2027-03-12", "March 12"),
            ("2027-03", "March"),
            ("2026-09-06", "September 6"),
            ("2027-06-05", "June 5"),
            ("2027-06", "June"),
            ("2027", "2027"),
        ];
        for (released, want) in cases {
            assert_eq!(date_worded(released, TODAY), want, "{released}");
        }
    }

    #[test]
    fn a_date_past_the_nine_months_and_a_date_behind_today_keep_their_year() {
        let cases = [
            ("2027-06-06", "June 6, 2027"),
            ("2027-07", "July 2027"),
            ("2026-09-05", "September 5, 2026"),
            ("2026-09-04", "September 4, 2026"),
        ];
        for (released, want) in cases {
            assert_eq!(date_worded(released, TODAY), want, "{released}");
        }
    }

    #[test]
    fn nine_months_from_december_lands_in_the_next_year() {
        assert_eq!(date_worded("2027-06-30", "2026-12-31"), "June 30");
        assert_eq!(date_worded("2027-10-01", "2026-12-31"), "October 1, 2027");
    }

    #[test]
    fn a_count_reads_its_noun_in_the_singular_where_it_is_one() {
        let cases = [
            (1, "movies", "1 movie"),
            (1_234, "movies", "1,234 movies"),
            (1, "series", "1 series"),
            (120, "series", "120 series"),
            (1, "titles", "1 title"),
            (42, "titles", "42 titles"),
            (1, "films", "1 film"),
            (40, "films", "40 films"),
            (1, "episodes", "1 episode"),
            (30, "episodes", "30 episodes"),
            (1, "franchises", "1 franchise"),
            (32, "franchises", "32 franchises"),
            (40, "films and series", "40 films and series"),
        ];
        for (count, nouns, want) in cases {
            assert_eq!(counted(count, nouns), want, "{count} {nouns}");
        }
    }

    #[test]
    fn a_count_marks_its_thousands() {
        let cases = [
            (0, "0 films"),
            (999, "999 films"),
            (1_000, "1,000 films"),
            (12_345, "12,345 films"),
            (1_234_567, "1,234,567 films"),
        ];
        for (count, want) in cases {
            assert_eq!(counted(count, "films"), want, "{count}");
        }
    }

    #[test]
    fn a_year_and_a_date_both_give_the_year() {
        assert_eq!(year("1999"), "1999");
        assert_eq!(year("2004-09-22"), "2004");
    }

    #[test]
    fn a_release_that_holds_no_year_gives_nothing() {
        assert_eq!(year(""), "");
        assert_eq!(year("soon"), "");
        assert_eq!(year("199"), "");
    }

    #[test]
    fn a_runtime_reads_as_hours_and_minutes() {
        assert_eq!(runtime(8_160), "2h 16m");
        assert_eq!(runtime(2_700), "45m");
        assert_eq!(runtime(7_200), "2h");
    }

    #[test]
    fn a_duration_under_a_minute_gives_nothing() {
        assert_eq!(runtime(0), "");
        assert_eq!(runtime(-1), "");
        assert_eq!(runtime(59), "");
    }

    #[test]
    fn a_line_that_carries_no_facts_is_empty_at_any_width() {
        assert_eq!(Line::of(&["", ""]).words(), "");
        assert_eq!(Line::of(&["", ""]).fitting(|_| true), "");
    }

    #[test]
    fn the_line_carries_only_the_facts_that_are_there() {
        assert_eq!(joined(&["Specimen", "", "1h 37m", ""]), "Specimen · 1h 37m");
        assert_eq!(joined(&["", ""]), "");
        assert_eq!(joined(&["Specimen"]), "Specimen");
    }
}
