use super::*;
use crate::catalog::{GenreSort, Order};

const TODAY: Date = Date {
    year: 2026,
    month: 12,
    day: 22,
};
const TOMORROW: Date = Date { day: 23, ..TODAY };

fn theme(slug: &str) -> Theme {
    Theme {
        slug: slug.into(),
        name: slug.to_uppercase().into(),
    }
}

fn member(id: &str, points: i64, rating: f64, released: &str) -> Member {
    Member {
        points,
        rating: Score::of(rating),
        key: id.into(),
        slot: Slot {
            id: id.into(),
            released: released.into(),
            ..Slot::default()
        },
    }
}

// Forty titles at the least points a member has, and ten far over it.
fn crowd() -> Vec<Member> {
    (0..50)
        .map(|number| {
            let points = if number % 5 == 0 { 12 } else { 4 };
            member(&format!("{number:02}"), points, 6.0, "1999")
        })
        .collect()
}

fn ids(members: &[Member]) -> Vec<&str> {
    members
        .iter()
        .map(|member| member.slot.id.as_str())
        .collect()
}

#[test]
fn the_strongest_lead_and_the_rating_breaks_a_tie() {
    let members = strongest(vec![
        member("b", 4, 7.0, ""),
        member("unrated", 4, 0.0, ""),
        member("a", 4, 7.0, ""),
        member("best", 4, 8.1, ""),
        member("strong", 9, 3.0, ""),
    ]);
    assert_eq!(ids(&members)[..4], ["strong", "best", "a", "b"]);
}

#[test]
fn a_day_picks_one_order_whatever_order_the_read_came_in() {
    let mut turned = crowd();
    turned.reverse();
    let today = picked(crowd(), &theme("christmas"), TODAY);

    assert_eq!(today, picked(turned, &theme("christmas"), TODAY));
    assert_ne!(today, picked(crowd(), &theme("christmas"), TOMORROW));
    assert_ne!(today, picked(crowd(), &theme("halloween"), TODAY));
    let mut whole = ids(&today);
    whole.sort_unstable();
    assert_eq!(
        whole,
        ids(&{
            let mut all = crowd();
            all.sort_by(|one, other| one.key.cmp(&other.key));
            all
        })
    );
}

// A film that a scan adds takes its own place, and every other film keeps
// its order. A person who comes back in the evening finds the same strip.
#[test]
fn a_new_member_moves_no_other() {
    for day in 0..60 {
        let today = Date::from_seconds(TODAY.seconds() + day * 86_400);
        let mut more = crowd();
        more.insert(20, member("new", 9, 7.0, "2024"));

        let mut after = picked(more, &theme("christmas"), today);
        after.retain(|member| member.slot.id != "new");

        assert_eq!(after, picked(crowd(), &theme("christmas"), today));
    }
}

// Ten titles in fifty are strong. A pick that ignored the points would put
// two of them in the first ten.
#[test]
fn the_strongest_are_likely_near_the_front() {
    let days = 200;
    let strong: usize = (0..days)
        .map(|day| {
            let today = Date::from_seconds(TODAY.seconds() + day * 86_400);
            picked(crowd(), &theme("christmas"), today)[..10]
                .iter()
                .filter(|member| member.points > 4)
                .count()
        })
        .sum();
    let mean = strong as f64 / days as f64;
    assert!((6.0..9.5).contains(&mean), "{mean} of the first ten");
}

#[test]
fn the_plain_orders_read_as_they_do_on_every_wall() {
    let members = vec![
        member("a", 4, 7.0, "1990"),
        member("b", 9, 5.0, "2001"),
        member("c", 4, 8.0, "1970"),
    ];
    let cases = [
        (Sort::Newest, ["b", "a", "c"]),
        (Sort::Oldest, ["c", "a", "b"]),
        (Sort::Highest, ["c", "a", "b"]),
        (Sort::Lowest, ["b", "a", "c"]),
        (Sort::Title, ["a", "b", "c"]),
    ];
    for (sort, want) in cases {
        let slots = ordered(members.clone(), &theme("summer"), SeasonSort::By(sort));
        let found: Vec<&str> = slots.iter().map(|slot| slot.id.as_str()).collect();
        assert_eq!(found, want, "{sort:?}");
        assert!(
            slots
                .iter()
                .all(|slot| slot.score.is_some() == sort.rates())
        );
    }
}

fn held(slug: &str, seasonal: bool, titles: u64) -> Held {
    Held {
        theme: theme(slug),
        seasonal,
        titles,
        episodes: 9,
    }
}

fn genre(weight: u64) -> Candidate {
    Candidate {
        query: Query::Genre {
            name: "Western".into(),
            order: Order::Released,
            sort: GenreSort::default(),
        },
        name: "Western".into(),
        weight,
    }
}

#[test]
fn the_subgenres_that_fill_a_strip_weigh_together_what_the_genres_do() {
    let held = [
        held("christmas", true, 51),
        held("heists", false, 18),
        held("road-movies", false, 3),
        held("spies", false, 42),
    ];
    let found: Vec<(String, u64, Kind)> = candidates(&held, &[genre(600)])
        .into_iter()
        .map(|candidate| {
            let kind = candidate.kind();
            (candidate.name, candidate.weight, kind)
        })
        .collect();
    assert_eq!(
        found,
        [
            ("HEISTS".to_string(), 180, Kind::Genre),
            ("SPIES".to_string(), 420, Kind::Genre)
        ]
    );
    let alone: Vec<u64> = candidates(&held, &[])
        .iter()
        .map(|candidate| candidate.weight)
        .collect();
    assert_eq!(alone, [18, 42]);
    assert!(candidates(&[], &[genre(600)]).is_empty());
}
