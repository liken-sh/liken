// The day's draw. The local civil date is the seed, so the page is the
// same all day and different tomorrow, and the draw is a pure function
// of the date and the pool, so a wrong page reproduces from those two
// alone. Each candidate has a turn of its own, from the date and its own
// name, so a film that a scan adds changes hardly anything on the page.

use std::collections::HashSet;

use super::pool::{Candidate, Kind};
use super::recency::{self, DRAWN};

/// A civil date in the process's own zone: the year, the month from one,
/// and the day of the month.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Date {
    pub year: i64,
    pub month: u8,
    pub day: u8,
}

impl Date {
    /// Today's date in the process's zone, through the crate's one read of
    /// the local time.
    pub fn today() -> Self {
        let local = crate::clock::local();
        Self {
            year: i64::from(local.tm_year) + 1900,
            month: (local.tm_mon + 1) as u8,
            day: local.tm_mday as u8,
        }
    }

    /// The date as the catalog writes one, yyyy-mm-dd.
    pub fn iso(self) -> String {
        format!("{:04}-{:02}-{:02}", self.year, self.month, self.day)
    }

    /// The date as Unix seconds at midnight UTC, through the same reader the
    /// catalog's dates go through, so there is one arithmetic and one
    /// midnight.
    pub fn seconds(self) -> i64 {
        recency::date_seconds(&self.iso()).unwrap_or(0)
    }

    /// The civil date of Unix seconds, Howard Hinnant's civil-from-days. A
    /// test names a date by its distance from today with it, so no test
    /// depends on the wall clock.
    pub fn from_seconds(seconds: i64) -> Self {
        let days = seconds.div_euclid(86_400) + 719_468;
        let era = days.div_euclid(146_097);
        let day_of_era = days - era * 146_097;
        let year_of_era =
            (day_of_era - day_of_era / 1_460 + day_of_era / 36_524 - day_of_era / 146_096) / 365;
        let day_of_year = day_of_era - (365 * year_of_era + year_of_era / 4 - year_of_era / 100);
        let month_index = (5 * day_of_year + 2) / 153;
        let day = day_of_year - (153 * month_index + 2) / 5 + 1;
        let month = if month_index < 10 {
            month_index + 3
        } else {
            month_index - 9
        };
        let year = year_of_era + era * 400 + i64::from(month <= 2);
        Self {
            year,
            month: month as u8,
            day: day as u8,
        }
    }

    // The seed: the date as one number, yyyymmdd, so two dates never share
    // one.
    fn seed(self) -> u64 {
        (self.year.unsigned_abs() * 10_000) + u64::from(self.month) * 100 + u64::from(self.day)
    }
}

/// The place of one candidate in one day's order, the lowest first. It
/// depends on the day, the candidate, and its weight, and on no other
/// candidate, so one that comes or goes changes the place of no other.
///
/// It is `-log2(u) / weight`, where `u` is a number from 0 to 1 that the
/// day and the name hash to. The lowest of these is each candidate as often
/// as its weight says, the same as a draw from a bag.
///
/// Two screens must show the same page, so there is no float here. A
/// machine's own library computes a float's logarithm, and two libraries
/// can differ in the last digit. This is all integers.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub(super) struct Turn(u128);

impl Turn {
    /// The turn of `name` in the order of `list` on this day. The list is
    /// part of the hash, so a film near the front of one strip is not near
    /// the front of every strip.
    pub(super) fn of(date: Date, list: &str, name: &str, weight: u64) -> Self {
        let hash = hashed(date.seed(), list, name);
        Self((u128::from(halvings(hash)) << 64) / u128::from(weight.max(1)))
    }
}

/// A number from the seed, the list, and a name in it. It is the same on
/// every machine.
pub(super) fn hashed(seed: u64, list: &str, name: &str) -> u64 {
    list.bytes()
        .chain([0])
        .chain(name.bytes())
        .fold(seed, |hash, byte| mixed(hash ^ u64::from(byte)))
}

/// One step of splitmix64, which spreads every bit of its input over the
/// whole number.
pub(super) fn mixed(seed: u64) -> u64 {
    let mut z = seed.wrapping_add(0x9E37_79B9_7F4A_7C15);
    z = (z ^ (z >> 30)).wrapping_mul(0xBF58_476D_1CE4_E5B9);
    z = (z ^ (z >> 27)).wrapping_mul(0x94D0_49BB_1331_11EB);
    z ^ (z >> 31)
}

// The binary digits after the point that `halvings` finds.
const DIGITS: u32 = 40;

// `-log2(hash / 2^64)`, times `2^DIGITS`: how many times 1 halves on the way
// down to the hash as a fraction. The leading zeros are the whole halvings.
// Each square of what remains gives one more binary digit, and the digit is
// 1 where the square reaches 2.
fn halvings(hash: u64) -> u64 {
    // Zero has no logarithm.
    let hash = hash | 1;
    let zeros = hash.leading_zeros();
    // From 1 to 2, with 63 binary digits after the point.
    let mut rest = hash << zeros;
    let mut digits = 0;
    for _ in 0..DIGITS {
        let square = u128::from(rest) * u128::from(rest);
        let digit = square >> 127;
        rest = (square >> (63 + digit)) as u64;
        digits = digits << 1 | digit as u64;
    }
    (u64::from(zeros + 1) << DIGITS) - digits
}

/// The draw: `DRAWN` candidates by their turns, and no two of one kind
/// until every kind that has candidates has been drawn once, so a page
/// shows a mix and not four genres. A kind that does not repeat is drawn
/// once at most. A candidate with no weight is never drawn.
pub fn draw(date: Date, pool: &[Candidate]) -> Vec<Candidate> {
    let mut turns: Vec<(Turn, String, &Candidate)> = pool
        .iter()
        .filter(|candidate| candidate.weight > 0)
        .map(|candidate| {
            let key = candidate.key();
            let turn = Turn::of(date, "", &key, candidate.weight);
            (turn, key, candidate)
        })
        .collect();
    turns.sort_by(|(turn, key, _), (other_turn, other_key, _)| {
        turn.cmp(other_turn).then_with(|| key.cmp(other_key))
    });
    let mut kinds: HashSet<Kind> = HashSet::new();
    let (first, again): (Vec<&Candidate>, Vec<&Candidate>) = turns
        .into_iter()
        .map(|(_, _, candidate)| candidate)
        .partition(|candidate| kinds.insert(candidate.kind()));
    first
        .into_iter()
        .chain(again.into_iter().filter(|other| other.kind().repeats()))
        .take(DRAWN)
        .cloned()
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::reception::Side;
    use crate::catalog::{GenreSort, Order, Query};

    fn genre(name: &str, weight: u64) -> Candidate {
        Candidate {
            query: Query::Genre {
                name: name.into(),
                order: Order::Released,
                sort: GenreSort::default(),
            },
            name: name.into(),
            weight,
        }
    }

    fn person(name: &str, weight: u64) -> Candidate {
        Candidate {
            query: Query::Person {
                library: "screening/features".into(),
                path: format!(".contributors/{name}"),
            },
            name: name.into(),
            weight,
        }
    }

    fn set(name: &str, weight: u64) -> Candidate {
        Candidate {
            query: Query::Set {
                library: "screening/features".into(),
                id: format!("set:{name}"),
            },
            name: name.into(),
            weight,
        }
    }

    fn date(year: i64, month: u8, day: u8) -> Date {
        Date { year, month, day }
    }

    fn names(drawn: &[Candidate]) -> Vec<&str> {
        drawn
            .iter()
            .map(|candidate| candidate.name.as_str())
            .collect()
    }

    fn kinds(drawn: &[Candidate]) -> Vec<Kind> {
        drawn.iter().map(Candidate::kind).collect()
    }

    // A pool with two of every kind, so every draw shows one of each and
    // then a repeat.
    fn mixed() -> Vec<Candidate> {
        vec![
            genre("Western", 200),
            genre("Drama", 40),
            person("A Player", 15),
            person("A Director", 4),
            set("The Cycle", 3),
            set("The Sequels", 2),
        ]
    }

    #[test]
    fn the_first_three_draws_are_one_of_each_kind_and_the_fourth_repeats_one() {
        for day in 1..=28 {
            let drawn = draw(date(2026, 9, day), &mixed());
            assert_eq!(drawn.len(), DRAWN);
            let first: HashSet<Kind> = kinds(&drawn[..3]).into_iter().collect();
            assert_eq!(first.len(), 3, "day {day}: {:?}", names(&drawn));
        }
    }

    fn list(side: Side, weight: u64) -> Candidate {
        Candidate {
            query: Query::Disputed { side },
            name: format!("{side:?}"),
            weight,
        }
    }

    #[test]
    fn a_pool_with_lists_draws_one_of_each_of_the_four_kinds() {
        let mut pool = mixed();
        pool.extend([list(Side::Viewers, 1), list(Side::Critics, 1)]);
        for day in 1..=28 {
            let drawn = draw(date(2026, 9, day), &pool);
            let distinct: HashSet<Kind> = kinds(&drawn).into_iter().collect();
            assert_eq!(distinct.len(), DRAWN, "day {day}: {:?}", names(&drawn));
        }
    }

    // A pool with no person and no set repeats a kind, and never the
    // lists, however heavy they are.
    #[test]
    fn a_day_never_draws_two_lists() {
        let pool = vec![
            genre("Western", 1),
            genre("Drama", 1),
            genre("Silent", 1),
            list(Side::Viewers, 500),
            list(Side::Critics, 500),
        ];
        for day in 1..=28 {
            let drawn = draw(date(2026, 9, day), &pool);
            let lists = kinds(&drawn)
                .into_iter()
                .filter(|kind| *kind == Kind::List)
                .count();
            assert_eq!((drawn.len(), lists), (DRAWN, 1), "day {day}");
        }
    }

    #[test]
    fn the_draw_is_fixed_by_the_date_and_the_pool() {
        let cases = [
            (
                date(2026, 9, 3),
                mixed(),
                vec!["Western", "A Player", "The Cycle", "Drama"],
            ),
            (
                date(2026, 9, 4),
                mixed(),
                vec!["Western", "The Cycle", "A Player", "Drama"],
            ),
            (
                date(2026, 9, 5),
                mixed(),
                vec!["A Director", "Western", "The Cycle", "Drama"],
            ),
            (
                date(2026, 9, 3),
                vec![genre("Western", 1), genre("Drama", 1)],
                vec!["Drama", "Western"],
            ),
        ];
        for (date, pool, expected) in cases {
            assert_eq!(names(&draw(date, &pool)), expected, "{date:?}");
        }
    }

    #[test]
    fn two_dates_draw_differently_where_the_pool_allows_it() {
        let pool: Vec<Candidate> = (1..=12)
            .map(|number| genre(&format!("Genre {number}"), 10))
            .collect();
        assert_ne!(
            names(&draw(date(2026, 9, 3), &pool)),
            names(&draw(date(2026, 9, 4), &pool))
        );
        assert_ne!(
            names(&draw(date(2026, 9, 3), &pool)),
            names(&draw(date(2025, 9, 3), &pool))
        );
    }

    #[test]
    fn a_draw_never_repeats_a_candidate_and_never_takes_one_with_no_weight() {
        let pool = vec![
            genre("Western", 5),
            genre("Silent", 0),
            person("A Player", 5),
        ];
        for day in 1..=28 {
            let drawn = draw(date(2026, 9, day), &pool);
            assert_eq!(drawn.len(), 2);
            assert!(!names(&drawn).contains(&"Silent"));
            let distinct: HashSet<&str> = names(&drawn).into_iter().collect();
            assert_eq!(distinct.len(), 2);
        }
    }

    #[test]
    fn a_pool_of_one_kind_draws_up_to_the_count() {
        let pool: Vec<Candidate> = (1..=6)
            .map(|number| genre(&format!("Genre {number}"), number))
            .collect();
        assert_eq!(draw(date(2026, 9, 3), &pool).len(), DRAWN);
        assert!(draw(date(2026, 9, 3), &[]).is_empty());
    }

    #[test]
    fn a_heavier_candidate_draws_more_often() {
        let pool = vec![genre("Western", 90), genre("Drama", 10)];
        let westerns = (1..=30)
            .filter(|day| draw(date(2026, 9, *day), &pool)[0].name == "Western")
            .count();
        assert!(westerns > 20, "{westerns} of 30");
    }

    // A library's worth of candidates: genres of a few hundred titles, and
    // people and sets of a few.
    fn library() -> Vec<Candidate> {
        let mut pool: Vec<Candidate> = (1..=24)
            .map(|number| genre(&format!("Genre {number}"), 20 * number))
            .collect();
        pool.extend((0..200).map(|number| person(&format!("Player {number}"), 4 + number % 9)));
        pool.extend((0..30).map(|number| set(&format!("Set {number}"), 4 + number % 3)));
        pool
    }

    fn sixty_days() -> impl Iterator<Item = Date> {
        let first = date(2026, 12, 22).seconds();
        (0..60).map(move |day| Date::from_seconds(first + day * 86_400))
    }

    // One new film adds one to the weight of each of its genres and its
    // people, and the page of that day is hardly ever another one.
    #[test]
    fn a_new_film_changes_few_days() {
        let mut more = library();
        for index in [2, 11, 23, 30, 31, 32, 33, 34, 225] {
            more[index].weight += 1;
        }
        let changed = sixty_days()
            .filter(|day| {
                draw(*day, &library()) != {
                    let mut drawn = draw(*day, &more);
                    for candidate in &mut drawn {
                        let held = library();
                        let before = held.iter().find(|held| held.query == candidate.query);
                        candidate.weight = before.expect("the same candidates").weight;
                    }
                    drawn
                }
            })
            .count();
        assert!(changed <= 3, "{changed} of 60 days");
    }

    // A candidate the pool gains takes one strip or none, and brings no
    // other with it.
    #[test]
    fn a_new_candidate_brings_no_other() {
        let mut more = library();
        more.insert(0, genre("Newcomer", 400));
        for day in sixty_days() {
            let before = draw(day, &library());
            let brought: Vec<Candidate> = draw(day, &more)
                .into_iter()
                .filter(|candidate| !before.contains(candidate))
                .filter(|candidate| candidate.name != "Newcomer")
                .collect();
            assert_eq!(brought, [], "{}", day.iso());
        }
    }

    // The logarithm in integers is the logarithm.
    #[test]
    fn the_halvings_of_a_hash_are_its_logarithm() {
        for hash in [1, 2, 3, 1 << 20, 12_345_678_901_234, 1 << 63, u64::MAX] {
            let want = 64.0 - ((hash | 1) as f64).log2();
            let found = halvings(hash) as f64 / f64::from(DIGITS).exp2();
            assert!((found - want).abs() < 1e-10, "{hash}: {found} {want}");
        }
        assert!(halvings(u64::MAX) > 0);
    }

    // Two numbers written down here, so a build for another machine that
    // came to others would fail.
    #[test]
    fn a_turn_is_the_same_number_on_every_machine() {
        let today = date(2026, 12, 22);
        assert_eq!(
            Turn::of(today, "christmas", "movie:1", 1).0,
            45_732_598_165_682_904_398_276_604_198_912
        );
        assert_eq!(
            Turn::of(today, "christmas", "movie:2", 1_728).0,
            8_647_572_970_830_530_551_775_785_415
        );
    }

    #[test]
    fn two_dates_never_share_a_seed() {
        assert_ne!(date(2026, 9, 3).seed(), date(2026, 9, 4).seed());
        assert_ne!(date(2026, 9, 3).seed(), date(2026, 10, 3).seed());
        assert_eq!(date(2026, 9, 3).seed(), 20_260_903);
    }

    #[test]
    fn a_date_reads_as_seconds_and_back() {
        for (date, seconds) in [
            (date(1970, 1, 1), 0),
            (date(2000, 3, 1), 951_868_800),
            (date(2024, 2, 29), 1_709_164_800),
            (date(2026, 9, 3), 1_788_393_600),
            (date(2026, 12, 31), 1_798_675_200),
        ] {
            assert_eq!(date.seconds(), seconds);
            assert_eq!(Date::from_seconds(seconds), date);
            assert_eq!(Date::from_seconds(seconds + 3_600), date);
        }
        assert_eq!(date(2026, 9, 3).iso(), "2026-09-03");
    }

    #[test]
    fn today_is_a_civil_date() {
        let today = Date::today();
        assert!(today.year >= 2026);
        assert!((1..=12).contains(&today.month));
        assert!((1..=31).contains(&today.day));
    }
}
