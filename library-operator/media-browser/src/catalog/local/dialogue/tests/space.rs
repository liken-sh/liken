// The index on a volume that it shares: when it stops, when it goes, and
// what it gives back.

use super::super::keep::{FILLING, LOOK, idle};
use super::super::room::Room;
use super::*;
use crate::catalog::local::clock::{Clock, Manual};

// More than the log of a few commits, as the real one is.
const RESERVE: u64 = 8 << 20;

// The bytes of the index and of the files SQLite keeps beside it.
fn size(index: &std::path::Path) -> u64 {
    ["", "-wal", "-shm"]
        .iter()
        .filter_map(|tail| {
            let mut name = index.as_os_str().to_owned();
            name.push(tail);
            fs::metadata(name).ok()
        })
        .map(|file| file.len())
        .sum()
}

impl Screen {
    // Films that each say many words few others say, so 100 of them take
    // some MiB of the index.
    fn talkative(&self, numbers: std::ops::RangeInclusive<i64>) {
        for number in numbers {
            let words: Vec<String> = (0..4_000)
                .map(|word| format!("{:x}", (number * 7_919 + word * 104_729) % 1_000_003))
                .collect();
            let lines: Vec<String> = words
                .chunks(20)
                .enumerate()
                .map(|(at, line)| {
                    let (minute, second) = (at / 60, at % 60);
                    let line = line.join(" ");
                    format!("00:{minute:02}:{second:02},000 --> 00:59:00,000\n{line}\n")
                })
                .collect();
            let first = format!("Bring the lantern.\n\n{}", lines.join("\n"));
            self.film(number, 5.0, &first);
        }
    }

    // What keeps the index on a real share of a volume: the free space is
    // what the index leaves of this many bytes.
    fn keeper_in(&self, bytes: u64) -> Keeper {
        let index = self.dialogue(0).index;
        let files = Files {
            free: Box::new(move || Some(bytes.saturating_sub(size(&index)))),
            ..self.files_with(RESERVE)
        };
        Keeper::new(Arc::new(files), Arc::new(Shared::default()), PATIENCE)
    }
}

#[test]
fn a_build_stops_at_the_reserve_and_what_it_wrote_answers() {
    let screen = Screen::new();
    screen.talkative(1..=300);
    let volume = 16 << 20;
    let mut keeper = screen.keeper_in(volume);
    assert_eq!(keeper.pass(Instant::now()).unwrap(), Pass::Pending);

    let left = volume - size(&screen.dialogue(0).index);
    assert!(left > RESERVE / 2, "{left} bytes are left");
    assert!((32..300).contains(&screen.indexed()));
    assert!(screen.finds("bring the lantern"));
}

// Rows leave a file that is too large for its volume, and it answers for
// the rest.
#[test]
fn an_index_on_a_short_volume_answers_and_shrinks_and_does_not_grow() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    screen.film(2, 5.0, "Bring the rope.");
    passed(&screen);
    screen.film(3, 5.0, "Bring the kettle.");
    screen.forget("path = 'film-2.mkv'");
    screen.free.store(RESERVE - 1, Ordering::Release);
    assert_eq!(
        screen.keeper(RESERVE).pass(Instant::now()).unwrap(),
        Pass::Pending
    );
    let found = ["bring the lantern", "bring the rope", "bring the kettle"];
    assert_eq!(found.map(|line| screen.finds(line)), [true, false, false]);
}

#[test]
fn a_volume_that_is_almost_full_loses_the_index_until_it_has_room() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    let mut keeper = screen.keeper(RESERVE);
    let index = screen.dialogue(0).index;
    let looks = [
        (u64::MAX, Pass::Done, true),
        (RESERVE / 4 - 1, Pass::Pending, false),
        // Room for what is there, and none for a new file.
        (RESERVE, Pass::Pending, false),
        (RESERVE * 2, Pass::Done, true),
    ];
    for (free, ended, there) in looks {
        screen.free.store(free, Ordering::Release);
        assert_eq!(keeper.pass(Instant::now()).unwrap(), ended, "{free}");
        assert_eq!(index.exists(), there, "{free}");
        assert_eq!(size(&index) > 0, there, "{free}");
    }
}

// The catalog fills the volume, and no row of dialogue says so.
#[test]
fn a_volume_that_fills_between_two_passes_loses_the_index_too() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    let mut keeper = screen.keeper(RESERVE);
    keeper.pass(Instant::now()).unwrap();
    screen.free.store(0, Ordering::Release);

    let mut clock = Manual::stopping_after(LOOK * 10);
    assert_eq!(idle(&mut keeper, 0, None, &mut clock), None);
    assert!(!screen.dialogue(0).index.exists());
    assert_eq!(keeper.look(), Room::Gone);
}

// The next retry can be an hour away.
#[test]
fn an_index_that_was_short_of_space_grows_as_soon_as_there_is_some() {
    for short in [RESERVE - 1, 0] {
        let screen = Screen::new();
        screen.film(1, 5.0, "Bring the lantern.");
        let mut keeper = screen.keeper(RESERVE);
        screen.free.store(short, Ordering::Release);
        assert_eq!(keeper.pass(Instant::now()).unwrap(), Pass::Pending);
        screen.free.store(u64::MAX, Ordering::Release);

        let hour = Duration::from_secs(60 * 60);
        let mut clock = Manual::new();
        let due = clock.now() + hour;
        assert_eq!(idle(&mut keeper, 0, Some(due), &mut clock), Some(0));
        assert_eq!(clock.elapsed(), LOOK);
    }
}

#[test]
fn an_index_gives_the_space_of_what_left_it_back() {
    let screen = Screen::new();
    screen.talkative(1..=200);
    passed(&screen);
    let index = screen.dialogue(0).index;
    let whole = size(&index);
    screen.forget("CAST(SUBSTR(path, 6) AS INTEGER) > 100");
    assert_eq!(passed(&screen), Pass::Done);
    assert!(size(&index) < whole * 6 / 10, "{} of {whole}", size(&index));
}

#[test]
fn a_text_that_got_shorter_gives_its_space_back() {
    let screen = Screen::new();
    screen.talkative(1..=100);
    passed(&screen);
    let index = screen.dialogue(0).index;
    let whole = size(&index);
    for number in 1..=100 {
        screen.text(
            &format!("film-{number}"),
            "Bring the lantern.",
            WRITTEN + 60,
        );
    }
    screen
        .catalog()
        .execute("UPDATE dialogue SET modified = ?", (WRITTEN + 60,))
        .unwrap();
    assert_eq!(passed(&screen), Pass::Done);
    assert!(size(&index) < whole * 8 / 10, "{} of {whole}", size(&index));
}

// A copy of the catalog that has just started has no rows yet, or a few.
// One that stays so is a library with no dialogue left.
#[test]
fn a_catalog_that_lost_most_rows_empties_the_index_only_after_a_wait() {
    let screen = Screen::new();
    for number in 1..=5 {
        screen.film(number, 5.0, "Bring the lantern.");
    }
    let mut keeper = screen.keeper(0);
    let start = Instant::now();
    keeper.pass(start).unwrap();

    screen.forget("path != 'film-1.mkv'");
    let late = start + FILLING - Duration::from_secs(1);
    for now in [start, late] {
        assert_eq!(keeper.pass(now).unwrap(), Pass::Pending);
        assert_eq!(screen.indexed(), 5);
    }
    screen.forget("1");
    assert_eq!(keeper.pass(start + FILLING).unwrap(), Pass::Done);
    assert!(!screen.dialogue(0).index.exists());
}

// The copy names more videos at each pass, and the index keeps the rest
// until it names them all.
#[test]
fn a_catalog_that_fills_costs_the_index_no_video() {
    let screen = Screen::new();
    for number in 1..=10 {
        screen.film(number, 5.0, "Bring the lantern.");
    }
    let mut keeper = screen.keeper(0);
    let start = Instant::now();
    keeper.pass(start).unwrap();
    screen.forget("1");
    keeper.pass(start).unwrap();
    for number in 1..=9 {
        screen.named(FEATURES, &format!("film-{number}"));
        assert_eq!(keeper.pass(start).unwrap(), Pass::Pending);
        assert_eq!(screen.indexed(), 10, "{number} are named");
    }
    screen.named(FEATURES, "film-10");
    assert_eq!(keeper.pass(start).unwrap(), Pass::Done);
    // The wait is over, so a video that leaves now leaves at once.
    screen.forget("path = 'film-1.mkv'");
    assert_eq!(keeper.pass(start).unwrap(), Pass::Done);
    assert_eq!(screen.indexed(), 9);
}

#[test]
fn a_catalog_that_fills_again_starts_a_new_wait() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    let mut keeper = screen.keeper(0);
    let start = Instant::now();
    keeper.pass(start).unwrap();
    screen.forget("1");
    assert_eq!(keeper.pass(start).unwrap(), Pass::Pending);
    screen.named(FEATURES, "film-1");
    assert_eq!(keeper.pass(start).unwrap(), Pass::Done);
    screen.forget("1");
    assert_eq!(keeper.pass(start + FILLING).unwrap(), Pass::Pending);
    assert_eq!(screen.indexed(), 1);
}

#[test]
fn a_catalog_with_no_dialogue_makes_no_file() {
    let screen = Screen::new();
    assert_eq!(passed(&screen), Pass::Done);
    assert!(!screen.dialogue(0).index.exists());
}
