// An episode's playback row: select on a still goes to it, it offers the
// buttons and the marks the movie page offers a film, and back returns to the
// still.

use super::super::*;
use super::serials::{SERIES, Serials};
use crate::catalog::Progress;
use crate::catalog::Selection;
use crate::screens::TitleMark;

// The one `Person` these cases record their plays against. The name is
// invented; a test names no person of a cluster.
const WATCHER: &str = "someone";

// How long every episode of the invented series is.
const RUNTIME: i64 = 2_760;

// The page with its focus on the first still, after the audience stopped
// at this second of the first episode, or with no play of theirs.
fn stopped_at(position: Option<i64>) -> (Series, Serials) {
    let mut source = Serials {
        progress: position
            .map(|position| Progress {
                position,
                duration: RUNTIME,
                finished: crate::catalog::progress::finished(position, RUNTIME, &[]),
                recorded: 100,
                season: 1,
                episode: 1,
                ..Progress::default()
            })
            .into_iter()
            .collect(),
        ..Serials::default()
    };
    let mut page = Series::open_at("screening/serials", SERIES, (1, 1), &mut source)
        .expect("the catalog holds it");
    progress::read(&mut page, &mut source, &[WATCHER.to_string()]);
    (page, source)
}

fn words(page: &Series) -> Vec<std::borrow::Cow<'static, str>> {
    page.buttons().iter().map(|button| button.word()).collect()
}

fn marks(page: &Series) -> Vec<&'static str> {
    page.after_the_buttons()
        .iter()
        .map(|(_, mark)| mark.words)
        .filter(|words| *words != "Trailer")
        .collect()
}

#[test]
fn select_on_a_still_opens_its_row_with_focus_on_the_first_button() {
    let (mut page, mut source) = stopped_at(Some(690));

    assert!(matches!(page.key("enter", &mut source), Step::Stay));

    assert_eq!(page.focus, Focus::Episode(0, 0));
    assert_eq!(page.focused().map(|still| still.episode), Some(1));
    assert_eq!(words(&page), ["Resume", "Start over"]);
    assert_eq!(marks(&page), ["Mark watched", "Clear progress"]);
}

#[test]
fn an_episodes_row_names_when_its_first_button_would_end() {
    let now = crate::clock::Time {
        hour: 21,
        minute: 30,
    };
    let (mut page, mut source) = stopped_at(Some(690));
    page.key("enter", &mut source);
    assert_eq!(
        page.focused().map(|still| still.ends(now)).as_deref(),
        Some("ends 10:05 pm")
    );

    let (mut page, mut source) = stopped_at(None);
    page.key("enter", &mut source);
    assert_eq!(
        page.focused().map(|still| still.ends(now)).as_deref(),
        Some("ends 10:16 pm")
    );
}

#[test]
fn the_row_of_an_episode_they_have_not_started_offers_play_and_the_watched_mark() {
    let (mut page, mut source) = stopped_at(None);
    page.key("enter", &mut source);

    assert_eq!(words(&page), ["Play"]);
    assert_eq!(marks(&page), ["Mark watched"]);
}

#[test]
fn the_row_of_an_episode_they_finished_offers_play_and_the_clear() {
    let (mut page, mut source) = stopped_at(Some(RUNTIME));
    page.focus = Focus::Still(0);
    page.key("enter", &mut source);

    assert_eq!(words(&page), ["Play"]);
    assert_eq!(marks(&page), ["Clear progress"]);
}

#[test]
fn back_closes_the_row_and_returns_to_the_still() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.key("enter", &mut source);

    assert!(matches!(page.escape(), Some(Step::Stay)));

    assert_eq!(page.focus, Focus::Still(0));
    assert!(page.escape().is_none());
}

#[test]
fn up_from_the_row_reaches_the_strip() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.key("enter", &mut source);

    assert!(matches!(page.key("up", &mut source), Step::Still));
    assert_eq!(page.focus, Focus::Episode(0, 0));
}

// Press these keys in order, and answer where focus stands after the last.
fn after(page: &mut Series, source: &mut Serials, keys: &[&str]) -> Focus {
    for key in keys {
        page.key(key, source);
    }
    page.focus
}

#[test]
fn down_from_any_place_on_the_row_returns_to_the_still_under_it() {
    for right in [0, 1, 2, 3] {
        let (mut page, mut source) = stopped_at(Some(690));
        page.key("enter", &mut source);
        after(&mut page, &mut source, &vec!["right"; right]);
        assert!(page.on_the_row(), "{right}");
        assert_eq!(after(&mut page, &mut source, &["down"]), Focus::Still(0));
    }
}

// The row is on the screen while focus is on the wall, so up from the first
// stills goes to it, on the episode focus left.
#[test]
fn up_from_the_first_stills_reaches_the_row_of_the_episode_it_left() {
    let (mut page, mut source) = stopped_at(None);
    assert_eq!(
        after(&mut page, &mut source, &["right", "right", "up"]),
        Focus::Episode(2, 0)
    );
    assert_eq!(page.focused().map(|still| still.episode), Some(3));
    assert_eq!(after(&mut page, &mut source, &["down"]), Focus::Still(2));
}

#[test]
fn left_and_right_move_over_the_buttons_and_the_marks_in_the_order_they_draw() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.key("enter", &mut source);
    let mut seen = vec![page.focus];
    for _ in 0..3 {
        seen.push(after(&mut page, &mut source, &["right"]));
    }
    assert_eq!(
        seen,
        [
            Focus::Episode(0, 0),
            Focus::Episode(0, 1),
            Focus::EpisodeMark(0, 0),
            Focus::EpisodeMark(0, 1),
        ]
    );
    let around: Vec<_> = seen
        .iter()
        .map(|focus| {
            page.focus = *focus;
            page.marked(crate::views::screen::FRAME).expect("a place")
        })
        .collect();
    assert!(
        around.is_sorted_by(|one, next| one.x < next.x),
        "{around:?}"
    );
    assert_eq!(
        after(&mut page, &mut source, &["left", "left", "left", "left"]),
        Focus::Episode(0, 0)
    );
}

#[test]
fn up_from_a_mark_reaches_the_strip_as_a_button_beside_it_does() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.focus = Focus::EpisodeMark(0, 1);

    assert!(matches!(page.key("up", &mut source), Step::Still));
    assert_eq!(page.focus, Focus::EpisodeMark(0, 1));
}

#[test]
fn back_over_a_mark_closes_the_row() {
    let (mut page, _) = stopped_at(Some(690));
    page.focus = Focus::EpisodeMark(0, 0);

    assert!(matches!(page.escape(), Some(Step::Stay)));
    assert_eq!(page.focus, Focus::Still(0));
}

#[test]
fn the_status_of_the_row_reads_where_the_audience_stands() {
    let cases = [
        (None, "Not started · 46m"),
        (Some(690), "11:30 watched · 34m remaining"),
        (Some(RUNTIME), "Watched"),
    ];
    for (position, words) in cases {
        let (page, _) = stopped_at(position);
        assert_eq!(page.stills[0].status().words, words);
    }
}

#[test]
fn a_progress_read_that_drops_a_mark_keeps_focus_on_a_mark_the_line_holds() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.focus = Focus::EpisodeMark(0, 1);
    source.progress[0].position = RUNTIME;
    source.progress[0].finished = true;

    progress::read(&mut page, &mut source, &[WATCHER.to_string()]);

    assert_eq!(marks(&page), ["Clear progress"]);
    assert_eq!(page.focus, Focus::EpisodeMark(0, 0));
}

#[test]
fn a_progress_read_that_shortens_the_row_keeps_focus_on_a_button_it_holds() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.focus = Focus::Episode(0, 1);
    source.progress[0].position = RUNTIME;
    source.progress[0].finished = true;

    progress::read(&mut page, &mut source, &[WATCHER.to_string()]);

    assert_eq!(words(&page), ["Play"]);
    assert_eq!(page.focus, Focus::Episode(0, 0));
}

// At rest the row draws the one mark that changes the most, and the others
// join it while focus is on the row.
#[test]
fn the_row_draws_its_other_marks_only_while_it_has_focus() {
    let drawn = |page: &Series| super::super::page::marks(page).len();
    let (mut page, mut source) = stopped_at(Some(690));
    assert_eq!(page.focus, Focus::Still(0));
    assert_eq!(drawn(&page), 1);
    page.key("enter", &mut source);
    assert_eq!(drawn(&page), page.after_the_buttons().len());
    assert!(drawn(&page) > 1);
}

#[test]
fn a_mark_on_a_still_the_wall_no_longer_holds_returns_to_the_first_still() {
    let (mut page, mut source) = stopped_at(Some(690));
    page.focus = Focus::EpisodeMark(99, 0);

    assert!(matches!(page.key("enter", &mut source), Step::Stay));
    assert_eq!(page.focus, Focus::Still(0));
}

#[test]
fn a_select_past_the_last_mark_marks_nothing() {
    let (mut page, mut source) = stopped_at(None);
    page.focus = Focus::EpisodeMark(0, 5);

    assert!(matches!(page.key("enter", &mut source), Step::Stay));
    assert_eq!(page.focus, Focus::EpisodeMark(0, 5));
}

// What the mark this many presses right of the first one asks for.
fn pressed(page: &mut Series, source: &mut Serials, right: usize) -> Step {
    page.focus = Focus::EpisodeMark(0, 0);
    for _ in 0..right {
        page.key("right", source);
    }
    page.key("enter", source)
}

#[test]
fn mark_watched_marks_the_episode_for_its_series_and_returns_to_the_still() {
    let (mut page, mut source) = stopped_at(Some(690));

    let Step::Mark {
        library,
        selection,
        mark,
        duration,
    } = pressed(&mut page, &mut source, 0)
    else {
        panic!("Mark watched marks the episode");
    };

    assert_eq!(library, "screening/serials");
    assert_eq!(
        selection,
        Selection::Episode {
            series: SERIES.into(),
            season: 1,
            episode: 1,
        }
    );
    assert_eq!(mark, TitleMark::Watched);
    assert_eq!(duration, RUNTIME);
    assert_eq!(page.focus, Focus::Still(0));
}

#[test]
fn clear_progress_clears_the_episode() {
    let (mut page, mut source) = stopped_at(Some(690));

    let Step::Mark { mark, .. } = pressed(&mut page, &mut source, 1) else {
        panic!("Clear progress marks the episode");
    };

    assert_eq!(mark, TitleMark::Cleared);
}

#[test]
fn a_mark_on_an_episode_no_play_names_takes_the_catalogs_running_time() {
    let (mut page, mut source) = stopped_at(None);

    let Step::Mark { duration, .. } = pressed(&mut page, &mut source, 0) else {
        panic!("Mark watched marks the episode");
    };

    assert_eq!(duration, page.stills[0].duration);
    assert!(duration > 0);
}
