use super::*;

const RATE: i64 = 48_000;

/// The place 0 went out at the position 1480000, 10 seconds after the files began.
const FILES: FilesClock = FilesClock {
    id: 1,
    cookie: 7,
    position: 1_480_000,
    nanoseconds: 0,
    frame: 480_000,
};
const START: Anchor = Anchor {
    at: 0,
    id: 1,
    cookie: 7,
    position: 1_480_000,
    doubt: 0.1,
};

/// An anchor at a later place, whose clock moved since the start.
fn later(at: i64, moved: i64, doubt: f64) -> Anchor {
    Anchor {
        at,
        position: START.position + at + moved,
        doubt,
        ..START
    }
}

fn placing(anchors: &[Anchor], clocks: &[FilesClock], late: Span) -> Placing {
    Placing {
        anchors: anchors.to_vec(),
        clocks: clocks.to_vec(),
        rates: Rates {
            files: RATE,
            song: RATE,
            late,
        },
        guess: None,
    }
}

/// Says where the parts of a take of 2 seconds are: the frame of the files, the length, and the
/// place in the song.
fn stretches(placing: &Placing, begin: i64) -> Vec<(i64, i64, i64)> {
    let parts = placing.stretches(begin, 2 * RATE);
    parts
        .iter()
        .map(|part| (part.from, part.frames, part.at))
        .collect()
}

#[test]
fn the_stretches_of_a_take() {
    let restarted = Anchor { cookie: 8, ..START };
    let after_a_gap = FilesClock {
        position: 1_528_000,
        frame: 528_960,
        ..FILES
    };
    for (name, anchors, clocks, begin, want) in [
        (
            "no break",
            vec![START],
            vec![FILES],
            0,
            vec![(480_000, 96_000, 0)],
        ),
        (
            "a beginning before the start",
            vec![START],
            vec![FILES],
            -48_000,
            vec![(432_000, 144_000, -48_000)],
        ),
        (
            "a beginning before the files",
            vec![START],
            vec![FILES],
            -528_000,
            vec![(0, 576_000, -480_000)],
        ),
        (
            "another anchor that agrees",
            vec![START, later(48_000, 20, 0.4)],
            vec![FILES],
            0,
            vec![(480_000, 96_000, 0)],
        ),
        (
            "another anchor that is surer",
            vec![START, later(48_000, 20, 0.05)],
            vec![FILES],
            0,
            vec![(480_020, 96_000, 0)],
        ),
        (
            "an anchor after a break",
            vec![START, later(48_000, 480, 0.1)],
            vec![FILES],
            0,
            vec![(480_000, 48_000, 0), (528_480, 48_000, 48_000)],
        ),
        (
            "files after a gap",
            vec![START],
            vec![FILES, after_a_gap],
            0,
            vec![(480_000, 48_000, 0), (528_960, 48_000, 48_000)],
        ),
        (
            "another run of PipeWire",
            vec![restarted],
            vec![FILES],
            0,
            vec![],
        ),
        ("no anchor", vec![], vec![FILES], 0, vec![]),
    ] {
        let placing = placing(&anchors, &clocks, Span::ZERO);
        assert_eq!(stretches(&placing, begin), want, "{name}");
    }
}

#[test]
fn a_take_begins_later_in_the_files_by_the_round_trip() {
    let placing = placing(&[START], &[FILES], Span::millis(6));
    assert_eq!(stretches(&placing, 0), [(480_288, 96_000, 0)]);
}

#[test]
fn only_a_break_is_a_new_clock() {
    let first = FilesClock {
        position: 48_000,
        frame: 0,
        ..FILES
    };
    let next = |id, cookie, frame| FilesClock {
        id,
        cookie,
        frame,
        position: 96_000,
        nanoseconds: 0,
    };
    for (name, next, want) in [
        ("the next line", next(1, 7, 48_000), 1),
        ("a gap of half a millisecond", next(1, 7, 48_024), 1),
        ("a gap of 10 milliseconds", next(1, 7, 48_480), 2),
        ("another clock", next(2, 7, 48_000), 2),
        ("another run of PipeWire", next(1, 8, 48_000), 2),
    ] {
        let mut placing = placing(&[], &[], Span::ZERO);
        placing.hear_clock(first);
        placing.hear_clock(next);
        assert_eq!(placing.clocks.len(), want, "{name}");
    }
}

/// A player that hasn't compared the clocks yet still gives a take its place, and it stays when
/// the player is gone.
#[test]
fn the_time_of_the_two_lines_gives_a_place() {
    let files = FilesClock {
        position: 480_000,
        nanoseconds: 5_000_000_000,
        frame: 96_000,
        ..FILES
    };
    let said = |at| Said {
        now: 5500.0,
        at,
        ..Said::default()
    };
    assert_eq!(anchor_by_time(&said(None), &files, RATE), None);
    let anchor = anchor_by_time(&said(Some(1000)), &files, RATE).unwrap();
    assert_eq!((anchor.at, anchor.position), (1000, 504_000));
    assert!(anchor.doubt > SURE_PLACE);

    let mut placing = placing(&[], &[files], Span::ZERO);
    assert_eq!(placing.stretches_or_guess(None, 1000, 2000), []);
    let want = [Stretch {
        from: 120_000,
        frames: 1000,
        at: 1000,
    }];
    for said in [Some(&said(Some(1000))), None] {
        assert_eq!(placing.stretches_or_guess(said, 1000, 2000), want);
    }
}
