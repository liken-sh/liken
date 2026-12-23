// The anniversaries of a release: which count of years is one, how near
// the day it must fall, and the order a strip of them reads in. The local
// catalog and the sample answer the same query, so one rule decides what
// both show.

use super::Slot;
use super::draw::Date;
use super::recency::date_seconds;

/// How many days on each side of today an anniversary may fall. A film
/// whose exact day is today is rare in a library of a thousand films,
/// and a week and a half on each side fills a strip on most days.
pub const WITHIN_DAYS: i64 = 10;

/// The count of years the oldest anniversary marks. The first films are
/// from the 1880s.
const OLDEST: i64 = 150;

const DAY: i64 = 86_400;

/// One film's anniversary: how many years it marks, and the day it falls
/// on.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Anniversary {
    pub years: i64,
    pub on: Date,
}

/// The anniversary a film released on this date reaches near today, or
/// nothing. A release that is not a full date has no day to fall on, so
/// it reaches none. A film released on February 29 marks it on March 1 in
/// a year with no such day.
pub fn of(released: &str, today: Date) -> Option<Anniversary> {
    let released = Date::from_seconds(date_seconds(released)?);
    // Early in January the day may be in the year before, and late in
    // December in the year after.
    (today.year - 1..=today.year + 1).find_map(|year| {
        let years = year - released.year;
        let day = Date { year, ..released }.seconds();
        let near = (day - today.seconds()).abs() <= WITHIN_DAYS * DAY;
        (near && marked(years)).then(|| Anniversary {
            years,
            on: Date::from_seconds(day),
        })
    })
}

/// The first and the last release date of each run of days that can hold
/// an anniversary near today, one run for each count of years. They are a
/// day wider than the rule at both ends, for February 29, and [`of`]
/// decides. A read finds each run in the index on the release date.
pub fn runs(today: Date) -> Vec<(String, String)> {
    let reach = (WITHIN_DAYS + 1) * DAY;
    let first = Date::from_seconds(today.seconds() - reach);
    let last = Date::from_seconds(today.seconds() + reach);
    let back = |date: Date, years: i64| {
        Date {
            year: date.year - years,
            ..date
        }
        .iso()
    };
    (1..=OLDEST)
        .filter(|years| marked(*years))
        .map(|years| (back(first, years), back(last, years)))
        .collect()
}

/// The slots that reach an anniversary near today: the nearest day first,
/// and the older film first where two are as near.
pub fn ordered(slots: Vec<Slot>, today: Date) -> Vec<Slot> {
    let mut found: Vec<((i64, i64), Slot)> = slots
        .into_iter()
        .filter_map(|slot| {
            let anniversary = of(&slot.released, today)?;
            let away = (anniversary.on.seconds() - today.seconds()).abs();
            Some(((away, -anniversary.years), slot))
        })
        .collect();
    found.sort_by(|(key, slot), (other_key, other)| {
        key.cmp(other_key)
            .then_with(|| slot.title.cmp(&other.title))
            .then_with(|| slot.library.cmp(&other.library))
            .then_with(|| slot.id.cmp(&other.id))
    });
    found.into_iter().map(|(_, slot)| slot).collect()
}

// Whether a count of years is an anniversary: every tenth, and the 25th
// and the 75th.
fn marked(years: i64) -> bool {
    years > 0 && (years % 10 == 0 || years == 25 || years == 75)
}

#[cfg(test)]
mod tests {
    use super::*;

    const TODAY: Date = Date {
        year: 2026,
        month: 12,
        day: 28,
    };

    fn slot(id: &str, released: &str) -> Slot {
        Slot {
            id: id.into(),
            title: format!("Film {id}"),
            released: released.into(),
            ..Slot::default()
        }
    }

    #[test]
    fn a_release_reaches_an_anniversary_within_ten_days_of_today() {
        let cases = [
            ("1996-12-28", Some((30, "2026-12-28"))),
            ("1996-12-18", Some((30, "2026-12-18"))),
            ("1996-12-17", None),
            ("2017-01-07", Some((10, "2027-01-07"))),
            ("2017-01-08", None),
            ("2001-12-20", Some((25, "2026-12-20"))),
            ("1951-12-20", Some((75, "2026-12-20"))),
            ("1926-12-20", Some((100, "2026-12-20"))),
            ("2011-12-20", None),
            ("2026-12-20", None),
            ("1996", None),
            ("1996-12", None),
            ("", None),
        ];
        for (released, want) in cases {
            let found = of(released, TODAY).map(|found| (found.years, found.on.iso()));
            let want = want.map(|(years, on)| (years, on.to_string()));
            assert_eq!(found, want, "{released}");
        }
    }

    #[test]
    fn a_late_december_release_reaches_its_anniversary_in_early_january() {
        let today = Date {
            year: 2027,
            month: 1,
            day: 3,
        };
        let cases = [
            ("1996-12-28", Some((30, "2026-12-28"))),
            ("1996-12-23", None),
            ("1997-01-05", Some((30, "2027-01-05"))),
        ];
        for (released, want) in cases {
            let found = of(released, today).map(|found| (found.years, found.on.iso()));
            let want = want.map(|(years, on)| (years, on.to_string()));
            assert_eq!(found, want, "{released}");
        }
    }

    #[test]
    fn a_leap_day_marks_its_anniversary_on_the_first_of_march() {
        let today = Date {
            year: 2026,
            month: 2,
            day: 25,
        };
        let found = of("1996-02-29", today).expect("thirty years");
        assert_eq!((found.years, found.on.iso()), (30, "2026-03-01".into()));
    }

    // Every release that reaches an anniversary is inside a run, or the
    // read would never see it.
    #[test]
    fn the_runs_hold_every_release_that_reaches_an_anniversary() {
        for month in [1, 2, 3, 7, 12] {
            for day in [1, 11, 28] {
                let today = Date {
                    year: 2029,
                    month,
                    day,
                };
                let runs = runs(today);
                let missed: Vec<String> = (0..366 * 30)
                    .map(|back| Date::from_seconds(today.seconds() - back * DAY).iso())
                    .filter(|released| of(released, today).is_some())
                    .filter(|released| {
                        !runs
                            .iter()
                            .any(|(first, last)| first <= released && released <= last)
                    })
                    .collect();
                assert!(missed.is_empty(), "{}: {missed:?}", today.iso());
            }
        }
    }

    #[test]
    fn the_nearest_day_leads_and_the_older_film_breaks_a_tie() {
        let slots = vec![
            slot("far", "1996-12-20"),
            slot("young", "2016-12-30"),
            slot("old", "1986-12-26"),
            slot("none", "1997-12-28"),
            slot("today", "2006-12-28"),
        ];
        let ids: Vec<String> = ordered(slots, TODAY)
            .into_iter()
            .map(|slot| slot.id)
            .collect();
        assert_eq!(ids, ["today", "old", "young", "far"]);
    }
}
