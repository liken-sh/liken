use super::*;
use crate::catalog::draw::Date;
use crate::catalog::reception::Side;
use crate::catalog::theme::Theme;
use crate::catalog::{Fold, SeasonSort, Slot, Sort};
use crate::screens::Item;
use crate::screens::home::Strip;

// The kinds as letters: a subgenre, a genre, a person, a set (`t`), a list, and
// a dot for a strip of no kind.
fn kind(letter: char) -> Option<Kind> {
    match letter {
        's' => Some(Kind::Subgenre),
        'g' => Some(Kind::Genre),
        'p' => Some(Kind::Person),
        't' => Some(Kind::Set),
        'l' => Some(Kind::List),
        _ => None,
    }
}

fn kinds(letters: &str) -> Vec<Option<Kind>> {
    letters.chars().map(kind).collect()
}

fn spread_out(above: char, letters: &str, below: char) -> String {
    let given: Vec<char> = letters.chars().collect();
    spread(kind(above), &kinds(letters), kind(below))
        .into_iter()
        .map(|index| given[index])
        .collect()
}

#[test]
fn no_two_of_a_kind_touch_while_another_is_left_to_part_them() {
    let cases = [
        // Every kind, and the others in the order the day drew them.
        ('.', "ssssgptl", '.', "sgspstsl"),
        ('.', "sssslptg", '.', "slspstsg"),
        // A kind that is missing.
        ('.', "ssssgpt", '.', "sgspsts"),
        ('.', "ssssgp", '.', "sgspss"),
        ('.', "ssss", '.', "ssss"),
        // A library that fills fewer subgenres, or none.
        ('.', "sssgptl", '.', "sgspstl"),
        ('.', "sgptl", '.', "sgptl"),
        ('.', "gptg", '.', "gptg"),
        ('.', "gpgg", '.', "gpgg"),
        ('.', "", '.', ""),
        // The strips around them have a kind too.
        ('s', "ssssgptl", '.', "gspstsls"),
        ('.', "ssssgptl", 's', "sgspstsl"),
        ('p', "pg", '.', "gp"),
        ('.', "gp", 'p', "pg"),
        ('p', "pgp", 'g', "gpp"),
        ('p', "ssssgptl", 'l', "sgspstls"),
        // A strip of no kind stands anywhere, and parts two of a kind.
        ('.', "pp.", '.', "p.p"),
        ('.', "...", '.', "..."),
    ];
    for (above, given, below, want) in cases {
        let found = spread_out(above, given, below);
        assert_eq!(found, want, "{above} {given} {below}");
    }
}

fn touching(above: char, letters: &str, below: char) -> usize {
    let line: Vec<char> = [above]
        .into_iter()
        .chain(letters.chars())
        .chain([below])
        .collect();
    line.windows(2)
        .filter(|pair| pair[0] != '.' && pair[0] == pair[1])
        .count()
}

// Every order of the letters.
fn orders(letters: &str) -> Vec<String> {
    if letters.is_empty() {
        return vec![String::new()];
    }
    letters
        .char_indices()
        .flat_map(|(at, letter)| {
            let rest = format!("{}{}", &letters[..at], &letters[at + 1..]);
            orders(&rest)
                .into_iter()
                .map(move |order| format!("{letter}{order}"))
        })
        .collect()
}

// Every line of up to five strips of three kinds and of none, between any two
// of the kinds.
#[test]
fn no_order_has_fewer_touches() {
    let letters = ['s', 'g', 'p', '.'];
    let mut lines = vec![String::new()];
    for length in 0..5 {
        let longer: Vec<String> = lines
            .iter()
            .filter(|line| line.len() == length)
            .flat_map(|line| letters.map(|letter| format!("{line}{letter}")))
            .collect();
        lines.extend(longer);
    }
    for (line, above, below) in lines.iter().flat_map(|line| {
        letters
            .into_iter()
            .flat_map(move |above| letters.map(|below| (line, above, below)))
    }) {
        let least = orders(line)
            .iter()
            .map(|order| touching(above, order, below))
            .min();
        let found = spread_out(above, line, below);
        assert_eq!(
            Some(touching(above, &found, below)),
            least,
            "{above} {line} {below}: {found}"
        );
    }
}

const TODAY: Date = Date {
    year: 2026,
    month: 12,
    day: 23,
};

fn subgenre(slug: &str) -> Query {
    Query::Subgenre {
        theme: Theme {
            slug: slug.into(),
            name: slug.into(),
        },
        sort: Sort::Newest,
    }
}

fn block(row: Row, items: usize) -> Block {
    let query = subgenre("any");
    let mut strip = Strip::new(row);
    strip.items = (0..items)
        .map(|_| Item::of(&query, Slot::default()))
        .collect();
    Block::Strip(strip)
}

// The person of the day fills no strip, so the anniversaries part the two
// subgenres, and the libraries stay under all of them.
#[test]
fn a_strip_that_holds_nothing_parts_no_two_others() {
    let fold = Fold::Shows { today: 0 };
    let person = Query::Person {
        library: "screening/features".into(),
        path: ".contributors/A Player".into(),
    };
    let anniversaries = Query::Anniversaries { today: TODAY };
    let disputed = Query::Disputed {
        side: Side::Viewers,
    };
    let blocks = vec![
        block(Row::Query(Query::Released { fold }), 4),
        block(Row::Query(Query::Added { fold }), 4),
        block(Row::Query(subgenre("heists")), 4),
        block(Row::Query(subgenre("spies")), 4),
        block(Row::Query(person.clone()), 0),
        block(Row::Query(anniversaries.clone()), 4),
        block(Row::Query(disputed.clone()), 0),
        block(Row::Libraries, 2),
    ];

    let rows: Vec<Row> = arrange(blocks).iter().map(Block::row).collect();

    assert_eq!(
        rows,
        [
            Row::Query(Query::Released { fold }),
            Row::Query(Query::Added { fold }),
            Row::Query(subgenre("heists")),
            Row::Query(anniversaries),
            Row::Query(subgenre("spies")),
            Row::Query(person),
            Row::Query(disputed),
            Row::Libraries,
        ]
    );
}

// The strips of a page as one word each. The season, the released strip, and
// the added strip separate the strips for the people who died.
fn named(name: &str) -> Row {
    let fold = Fold::Shows { today: 0 };
    let theme = Theme {
        slug: "christmas".into(),
        name: "Christmas".into(),
    };
    let entry = |name: &str| {
        (
            "screening/features".to_string(),
            format!(".contributors/{name}"),
        )
    };
    let query = match name {
        "banner" => return Row::Banner,
        "continue" => return Row::Continue,
        "libraries" => return Row::Libraries,
        "shared" => Query::InMemoriam { today: TODAY },
        "season" => Query::Season {
            theme,
            sort: SeasonSort::Picked(TODAY),
        },
        "episodes" => Query::SeasonEpisodes {
            theme,
            picked: Some(TODAY),
        },
        "released" => Query::Released { fold },
        "added" => Query::Added { fold },
        "person" => {
            let (library, path) = entry(name);
            Query::Person { library, path }
        }
        "list" => Query::Anniversaries { today: TODAY },
        own if own.starts_with("own") => {
            let (library, path) = entry(own);
            Query::Remembered { library, path }
        }
        other => subgenre(other),
    };
    Row::Query(query)
}

// The names of the strips a person sees, in the order the page has them. The
// names are of the strips in the order `rows` gives them, and one in brackets
// holds nothing.
fn arranged(names: &str) -> String {
    let blocks: Vec<Block> = names
        .split(' ')
        .map(|name| match name.strip_prefix('(') {
            Some(empty) => block(named(empty.trim_end_matches(')')), 0),
            None => block(named(name), 4),
        })
        .collect();
    let names: Vec<&str> = names
        .split(' ')
        .map(|name| name.trim_matches(['(', ')']))
        .collect();
    arrange(blocks)
        .iter()
        .filter(|block| !block.is_empty())
        .filter_map(|block| names.iter().find(|name| named(name) == block.row()))
        .copied()
        .collect::<Vec<&str>>()
        .join(" ")
}

#[test]
fn the_strips_for_the_people_who_died_stand_apart() {
    let cases = [
        (
            "a season, and three of them",
            "continue shared own1 own2 season episodes released added heists libraries",
            "continue shared season episodes own1 released own2 added heists libraries",
        ),
        (
            "no season",
            "continue shared own1 own2 released added heists libraries",
            "continue shared released own1 added own2 heists libraries",
        ),
        (
            "two of them",
            "continue shared own1 season episodes released added heists libraries",
            "continue shared season episodes own1 released added heists libraries",
        ),
        (
            "one of them",
            "continue shared season released added heists libraries",
            "continue shared season released added heists libraries",
        ),
        (
            "nobody in the shared strip",
            "continue own1 own2 season released added heists libraries",
            "continue own1 season own2 released added heists libraries",
        ),
        (
            "a shared strip that holds nothing",
            "continue (shared) own1 own2 season released added heists libraries",
            "continue own1 season own2 released added heists libraries",
        ),
        (
            "none of them",
            "continue season episodes released added heists libraries",
            "continue season episodes released added heists libraries",
        ),
        (
            "nobody at the screen",
            "shared own1 released added heists libraries",
            "shared released own1 added heists libraries",
        ),
        (
            "a season with episodes alone",
            "continue shared own1 (season) episodes released added heists libraries",
            "continue shared episodes own1 released added heists libraries",
        ),
        (
            "a season that holds nothing",
            "continue shared own1 own2 (season) (episodes) released added heists libraries",
            "continue shared released own1 added own2 heists libraries",
        ),
        (
            "nothing released",
            "continue shared own1 own2 (released) added heists spies list libraries",
            "continue shared added own1 heists own2 spies list libraries",
        ),
        (
            "nothing added",
            "continue shared own1 own2 released (added) heists spies list libraries",
            "continue shared released own1 heists own2 spies list libraries",
        ),
        (
            "nothing released or added",
            "continue shared own1 own2 (released) (added) heists spies list libraries",
            "continue shared heists own1 spies own2 list libraries",
        ),
        (
            "the day's person under the last of them",
            "continue shared own1 own2 released added person list libraries",
            "continue shared released own1 added own2 list person libraries",
        ),
        (
            "the day's person beside one that is left over",
            "continue shared own1 own2 released (added) heists spies person list libraries",
            "continue shared released own1 heists own2 spies person list libraries",
        ),
        (
            "nothing to part them",
            "continue shared own1 own2 (released) (added) libraries",
            "continue shared own1 own2 libraries",
        ),
    ];
    for (name, given, want) in cases {
        assert_eq!(arranged(given), want, "{name}");
    }
}
