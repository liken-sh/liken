//! Which answers of a store make a program write its rows again, how often it
//! does that, and what it waits for.

use std::cell::RefCell;

use super::*;

fn row(table: &str, key: &str) -> Row {
    Row {
        table: table.into(),
        key: vec![key.into()],
    }
}

fn is_own(row: &Row) -> bool {
    row.table == "plays" && row.key == ["play-1"]
}

#[test]
fn a_program_answers_only_for_its_own_rows() {
    let (own, other) = (row("plays", "play-1"), row("plays", "play-2"));
    let again = |rows: &[&Row], counted| {
        Some(WriteAgain {
            rows: rows.iter().map(|row| (*row).clone()).collect(),
            counted,
        })
    };
    let cases = [
        ("no row", Doubts::default(), None),
        (
            "rows of others",
            Doubts {
                rows: vec![other.clone(), row("play_people", "play-1")],
                ..Doubts::default()
            },
            None,
        ),
        (
            "one of its own among others",
            Doubts {
                rows: vec![other.clone(), own.clone()],
                ..Doubts::default()
            },
            again(&[&own], false),
        ),
        (
            "rows without a name",
            Doubts {
                rows: vec![other],
                unnamed: 3,
                ..Doubts::default()
            },
            again(&[], true),
        ),
        (
            "a replaced row that nobody can name",
            Doubts {
                replaced: true,
                ..Doubts::default()
            },
            again(&[], true),
        ),
    ];
    for (name, doubts, expected) in cases {
        assert_eq!(doubts.none(), name == "no row", "{name}");
        assert_eq!(WriteAgain::about(doubts, &is_own), expected, "{name}");
    }
}

#[test]
fn the_text_names_tables_and_no_key() {
    let cases = [
        (
            WriteAgain::default(),
            "the copy of the store is another one now, so the rows have to be written again",
        ),
        (
            WriteAgain {
                rows: vec![
                    row("plays", "a"),
                    row("play_people", "b"),
                    row("plays", "c"),
                ],
                counted: true,
            },
            "damage or another node replaced rows, so the rows have to be written again: \
             1 of play_people, 2 of plays, rows that the store does not name",
        ),
    ];
    for (again, text) in cases {
        assert_eq!(again.to_string(), text);
    }
}

// The answers of a store to one wait after the other.
#[derive(Clone, Copy)]
enum Answer {
    Safe,
    AnotherCopy,
    OwnRow,
    NoName,
    Fails,
}

fn answer(answer: Answer) -> Result<(), Error> {
    let own = WriteAgain {
        rows: vec![row("plays", "play-1")],
        counted: false,
    };
    let unnamed = WriteAgain {
        rows: vec![],
        counted: true,
    };
    match answer {
        Answer::Safe => Ok(()),
        Answer::AnotherCopy => Err(WriteAgain::default().into()),
        Answer::OwnRow => Err(own.into()),
        Answer::NoName => Err(unnamed.into()),
        Answer::Fails => Err(Error::other("the agent refused")),
    }
}

// What a wait did: its end, the waits for one write each, and how many rows each
// repeat got.
struct Ran {
    end: Result<(), Error>,
    waits: Vec<(i64, i64)>,
    named: Vec<usize>,
}

// Runs a wait for a write of the counters 0 to 2. Each repeat is one of the
// writes.
fn run(answers: &[Answer], repeats: &[(i64, i64)]) -> Ran {
    let written = |(from, through)| Written {
        site: 7,
        from,
        through,
    };
    let (waits, named) = (RefCell::new(Vec::new()), RefCell::new(Vec::new()));
    let end = until_durable(
        written((0, 2)),
        |asked| {
            waits.borrow_mut().push((asked.from, asked.through));
            answer(answers[waits.borrow().len() - 1])
        },
        |rows| {
            named.borrow_mut().push(rows.len());
            Ok(written(repeats[named.borrow().len() - 1]))
        },
    );
    Ran {
        end,
        waits: waits.into_inner(),
        named: named.into_inner(),
    }
}

#[test]
fn a_wait_ends_when_the_rows_are_safe() {
    use Answer::{AnotherCopy, Fails, NoName, OwnRow, Safe};
    type Case<'a> = (
        &'a str,
        &'a [Answer],
        &'a [(i64, i64)],
        bool,
        &'a [(i64, i64)],
        &'a [usize],
    );
    let cases: [Case; 8] = [
        (
            "safe at once",
            &[Safe, Safe],
            &[],
            true,
            &[(0, 2), (2, 2)],
            &[],
        ),
        (
            "another copy",
            &[AnotherCopy, Safe, Safe],
            &[(5, 6)],
            true,
            &[(0, 2), (5, 6), (6, 6)],
            &[0],
        ),
        (
            "a row of an earlier edit",
            &[Safe, OwnRow, Safe, Safe],
            &[(2, 3)],
            true,
            &[(0, 2), (2, 2), (2, 3), (3, 3)],
            &[1],
        ),
        (
            "a repeat that changed nothing",
            &[OwnRow, Safe],
            &[(4, 4)],
            true,
            &[(0, 2), (4, 4)],
            &[1],
        ),
        (
            "rows without a name that are those of others",
            &[NoName, NoName],
            &[(4, 4)],
            true,
            &[(0, 2), (4, 4)],
            &[0],
        ),
        (
            "rows without a name after a change",
            &[NoName, NoName, Safe],
            &[(4, 5), (5, 5)],
            true,
            &[(0, 2), (4, 5), (5, 5)],
            &[0, 0],
        ),
        (
            "a row that never gets safe",
            &[OwnRow, OwnRow, OwnRow],
            &[(2, 3), (3, 4)],
            false,
            &[(0, 2), (2, 3), (3, 4)],
            &[1, 1],
        ),
        (
            "an answer that says nothing of the rows",
            &[Fails],
            &[],
            false,
            &[(0, 2)],
            &[],
        ),
    ];
    for (name, answers, repeats, safe, waits, named) in cases {
        let ran = run(answers, repeats);
        assert_eq!(ran.end.is_ok(), safe, "{name}: {:?}", ran.end);
        assert_eq!(ran.waits, waits, "{name}");
        assert_eq!(ran.named, named, "{name}");
    }
}

#[test]
fn a_repeat_that_fails_ends_the_wait() {
    let end = until_durable(
        Written {
            site: 7,
            from: 0,
            through: 1,
        },
        |_| answer(Answer::OwnRow),
        |_| Err(Error::other("the disk is full")),
    );
    assert_eq!(end.unwrap_err().to_string(), "the disk is full");
}
