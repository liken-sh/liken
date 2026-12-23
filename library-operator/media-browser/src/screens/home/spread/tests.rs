use super::*;
use crate::catalog::draw::Date;
use crate::catalog::reception::Side;
use crate::catalog::theme::Theme;
use crate::catalog::{Fold, Slot, Sort};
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
