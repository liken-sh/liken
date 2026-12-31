use grid::{Grid, TICKS_PER_QUARTER_NOTE};

fn set(grid: &mut Grid, line: &str) -> Result<(), String> {
    let words: Vec<&str> = line.split(' ').collect();
    grid.set(words[0], &words[1..])
}

#[test]
fn the_settings_of_a_grid() {
    let mut grid = Grid::default();
    for line in ["tempo 84", "meter 6/8", "swing 16 60"] {
        set(&mut grid, line).unwrap();
    }
    assert_eq!((grid.tempo, grid.beats, grid.unit), (84, 6, 8));
    assert_eq!(
        (grid.swing_note, grid.swing),
        (TICKS_PER_QUARTER_NOTE / 4, 60.0)
    );
    assert_eq!(grid.bar_length(), 3 * TICKS_PER_QUARTER_NOTE);
    assert!(!Grid::is_setting("late"));
}

#[test]
fn a_swing_can_have_a_percent_sign() {
    for line in [
        "swing 8 66.6",
        "swing 8 66.6%",
        "swing 8 66.6 %",
        "swing 8  66.6",
    ] {
        let mut grid = Grid::default();
        set(&mut grid, line).unwrap();
        assert_eq!(grid.swing, 66.6, "{line}");
    }
}

/// A number with a slip in it isn't read as another number.
#[test]
fn a_mistyped_swing_is_refused() {
    for swing in [
        "8 66.6.",
        "8 66.6.7",
        "8 66,6",
        "8 6O",
        "8 62x",
        "8 62 70",
        "8 62 percent",
        "8 62%%",
        "8 62% 70",
        "8x 62",
        "8.5 62",
        "8% 62",
        "8 +62",
        "8 6e1",
        "8 .62",
        "862",
    ] {
        let error = set(&mut Grid::default(), &format!("swing {swing}"));
        let want = format!(
            "swing is \"{swing}\", want 8 or 16 for the notes that swing, and 50 to 75 percent, such as: swing 8 62"
        );
        assert_eq!(error, Err(want));
    }
}

#[test]
fn mistakes_in_a_setting() {
    for (line, want) in [
        (
            "tempo fast",
            "tempo is \"fast\", want quarter notes in a minute, from 20 to 300",
        ),
        ("tempo 301", "tempo is \"301\""),
        ("meter 4", "meter is \"4\", want one such as 3/4"),
        ("meter x/4", "meter is \"x/4\""),
        ("meter 4/3", "meter is \"4/3\""),
        ("swing 4 60", "swing is \"4 60\", want 8 or 16"),
        ("swing 8 80", "swing is \"8 80\""),
        ("swing 8 .", "swing is \"8 .\""),
    ] {
        let error = set(&mut Grid::default(), line).unwrap_err();
        assert!(error.starts_with(want), "{line}: {error}");
    }
}

fn a_grid(tempo: i64, beats: i64, bars: &[i64]) -> Grid {
    Grid {
        tempo,
        beats,
        bars: bars.to_vec(),
        ..Grid::default()
    }
}

#[test]
fn the_steps_of_a_line() {
    assert_eq!(a_grid(100, 4, &[1]).step("root", 16), Ok(120));
    assert_eq!(a_grid(100, 4, &[1]).step("root", 12), Ok(160));
    for (grid, steps, want) in [
        (
            a_grid(100, 3, &[1]),
            7,
            "root has 7 steps, which don't divide a bar of 3/4",
        ),
        (a_grid(100, 4, &[1]), 0, "root has 0 steps"),
        (
            a_grid(100, 4, &[]),
            16,
            "root comes before the first line with bars",
        ),
        (a_grid(0, 4, &[1]), 16, "root comes before the tempo"),
    ] {
        let error = grid.step("root", steps).unwrap_err();
        assert!(error.starts_with(want), "{error}");
    }
}

#[test]
fn the_bars() {
    let mut grid = Grid::default();
    grid.set_bars(&["1", "3"]).unwrap();
    assert_eq!((grid.last, &grid.bars[..]), (3, &[1, 3][..]));
    grid.set_bars(&["2"]).unwrap();
    assert_eq!((grid.last, &grid.bars[..]), (3, &[2][..]));
    for words in [&[][..], &["0"], &["65"], &["1-3"]] {
        assert!(grid.set_bars(words).is_err(), "{words:?}");
    }
}

#[test]
fn swung() {
    const EIGHTH: i64 = 240;
    const SIXTEENTH: i64 = 120;
    let eighths = Grid {
        swing: 60.0,
        ..Grid::default()
    };
    let sixteenths = Grid {
        swing_note: SIXTEENTH,
        ..eighths.clone()
    };
    for (name, grid, at, step, want) in [
        ("on the beat", &eighths, 480, EIGHTH, 480),
        ("the second eighth", &eighths, 720, EIGHTH, 768),
        ("a sixteenth before it", &eighths, 120, SIXTEENTH, 144),
        ("a sixteenth after it", &eighths, 360, SIXTEENTH, 384),
        ("a triplet", &eighths, 320, 160, 320),
        ("the second sixteenth", &sixteenths, 120, SIXTEENTH, 144),
        (
            "an eighth while the sixteenths swing",
            &sixteenths,
            240,
            EIGHTH,
            240,
        ),
    ] {
        assert_eq!(grid.swung(at, step), want, "{name}");
    }
}
