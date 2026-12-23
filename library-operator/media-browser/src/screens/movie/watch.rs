// The line under a page's playback row: where the audience stands in the
// work, and the two marks that change it. The playback row holds only the
// buttons that start a play, so a press there always plays something. The
// marks are bookkeeping, and they draw on this line beside the status
// they change. A movie's page and an episode's row draw the same line.

use super::row;
use crate::catalog::Progress;
use crate::catalog::progress::{self, Finish};
use crate::clock;
use crate::screens::TitleMark;
use crate::screens::facts;
use crate::screens::recommend::Told;
use crate::views::icon::Icon;
use crate::views::watch as line;

/// One mark on the status line. Each one applies to everyone at the
/// screen, at once.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Mark {
    /// Mark the work watched.
    Watched,
    /// Clear the work's progress.
    Cleared,
    /// Recommend the title to somebody who is not at the screen. It changes
    /// no progress.
    Recommend,
}

impl Mark {
    /// The mark as the status line draws it. What the title's page says about
    /// recommendations gives the mark that recommends it its words and faces.
    pub fn drawn(self, told: &Told) -> line::Mark<'_> {
        match self {
            Self::Watched => line::Mark {
                icon: Icon::Check,
                words: "Mark watched",
                to: &[],
            },
            Self::Cleared => line::Mark {
                icon: Icon::Undo,
                words: "Clear progress",
                to: &[],
            },
            Self::Recommend => told.mark(),
        }
    }

    /// The mark the bus message carries, or nothing for the one that changes
    /// no progress.
    pub fn title(self) -> Option<TitleMark> {
        match self {
            Self::Watched => Some(TitleMark::Watched),
            Self::Cleared => Some(TitleMark::Cleared),
            Self::Recommend => None,
        }
    }
}

/// The marks the line offers for this progress. Mark watched stands on a
/// work the audience has not finished, and Clear progress on a work they
/// started. A cleared work is not started, so the two marks undo each
/// other. Every work offers at least one of the two.
pub fn marks(progress: Option<&Progress>) -> Vec<Mark> {
    let mut marks = Vec::with_capacity(2);
    if !progress.is_some_and(|progress| progress.finished) {
        marks.push(Mark::Watched);
    }
    if row::started(progress) {
        marks.push(Mark::Cleared);
    }
    marks
}

/// What the line says about where the audience stands.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Status {
    /// The words of the line.
    pub words: String,
    /// Whether the audience finished the work, which draws a check
    /// before the words.
    pub finished: bool,
}

/// The status for this progress, in a work of this duration in seconds.
/// The duration is the one a mark states: the play's own where it names
/// one, and the catalog's running time where it does not. A part the
/// duration cannot give, such as the time left in a work of unknown
/// length, leaves the line with no gap and no separator.
///
/// `finish` says how a finished work was finished. A play on a screen
/// names the month it finished in, a mark says it was marked, and a row
/// from outside the cluster says only that the work was watched.
/// `together` is true while more than one person watches, so the words
/// say they are about the whole audience, and the faces after them say
/// where each person stands.
pub fn status(
    progress: Option<&Progress>,
    finish: Option<Finish>,
    duration: i64,
    together: bool,
) -> Status {
    let with = match together {
        true => " together",
        false => "",
    };
    let words = match progress {
        Some(progress) if progress.finished => {
            return Status {
                words: finished(finish, with),
                finished: true,
            };
        }
        Some(progress) if row::resuming(Some(progress)) => {
            let remaining = facts::runtime(duration - progress.position);
            facts::joined(&[
                &format!(
                    "{} watched{with}",
                    progress::position(progress.position, duration)
                ),
                &match remaining.is_empty() {
                    true => String::new(),
                    false => format!("{remaining} remaining"),
                },
            ])
        }
        _ => facts::joined(&[&format!("Not started{with}"), &facts::runtime(duration)]),
    };
    Status {
        words,
        finished: false,
    }
}

// The words for a finished work. A mark is one press for everyone at the
// screen, so its words take no "together".
fn finished(finish: Option<Finish>, with: &str) -> String {
    match finish {
        Some(Finish::Played { at }) => {
            let (year, month) = clock::month_of(at);
            facts::joined(&[&format!("Watched{with}"), &facts::month_year(year, month)])
        }
        Some(Finish::Marked) => "Marked watched".to_string(),
        Some(Finish::Recorded) | None => format!("Watched{with}"),
    }
}

/// What the status line says beside one person's face: "watched" where
/// they finished the film, the share they reached where they are in the
/// middle of it, and "not started" where they have no play of it. The
/// share is a whole percent between 1 and 99, so a play that has started
/// never reads as 0 and one that has not finished never reads as 100.
pub fn person(share: Option<f32>, finished: bool) -> String {
    if finished {
        return "watched".to_string();
    }
    match share.filter(|share| *share > 0.0) {
        Some(share) => format!("{}%", ((share * 100.0).round() as i64).clamp(1, 99)),
        None => "not started".to_string(),
    }
}

/// How many seconds a press on the playback row's first button plays, in
/// a work of this duration: the rest of a work they are in the middle of,
/// which Resume plays, and the whole of any other, which Play plays.
pub fn left(progress: Option<&Progress>, duration: i64) -> i64 {
    match progress {
        Some(progress) if row::resuming(Some(progress)) => duration - progress.position,
        _ => duration,
    }
}

/// The share of the work the bar under the playback row draws: none on a
/// work the audience has not started, the whole bar on one they finished,
/// and the share they reached on one they are in the middle of.
pub fn share(progress: Option<&Progress>) -> f32 {
    match progress {
        Some(progress) if progress.finished => 1.0,
        Some(progress) if row::resuming(Some(progress)) => progress.played().fraction(),
        _ => 0.0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // The film of these cases: 1h 39m 42s long.
    const RUNTIME: i64 = 5_982;

    fn reached(position: i64, duration: i64, finished: bool) -> Progress {
        Progress {
            position,
            duration,
            finished,
            ..Progress::default()
        }
    }

    #[test]
    fn a_work_they_have_not_started_offers_the_watched_mark_alone() {
        assert_eq!(marks(None), [Mark::Watched]);
        assert_eq!(marks(Some(&reached(0, RUNTIME, false))), [Mark::Watched]);
    }

    #[test]
    fn a_work_they_are_in_the_middle_of_offers_both_marks() {
        assert_eq!(
            marks(Some(&reached(787, RUNTIME, false))),
            [Mark::Watched, Mark::Cleared]
        );
    }

    #[test]
    fn a_work_they_finished_offers_the_clear_alone() {
        assert_eq!(
            marks(Some(&reached(RUNTIME, RUNTIME, true))),
            [Mark::Cleared]
        );
    }

    #[test]
    fn every_mark_carries_its_own_word_glyph_and_bus_mark() {
        let told = Told {
            to: vec!["ada".to_string()],
            ..Told::default()
        };
        let cases = [
            (
                Mark::Watched,
                "Mark watched",
                Icon::Check,
                Some(TitleMark::Watched),
            ),
            (
                Mark::Cleared,
                "Clear progress",
                Icon::Undo,
                Some(TitleMark::Cleared),
            ),
            (Mark::Recommend, "Recommended to", Icon::Tell, None),
        ];
        for (mark, words, icon, title) in cases {
            let drawn = mark.drawn(&told);
            assert_eq!(
                (drawn.words, drawn.icon, mark.title()),
                (words, icon, title)
            );
        }
        assert_eq!(Mark::Recommend.drawn(&told).to, ["ada"]);
    }

    #[test]
    fn the_first_button_plays_the_rest_of_a_work_they_are_in_and_all_of_any_other() {
        let cases = [
            (None, RUNTIME),
            (Some(reached(0, RUNTIME, false)), RUNTIME),
            (Some(reached(787, RUNTIME, false)), RUNTIME - 787),
            (Some(reached(RUNTIME, RUNTIME, true)), RUNTIME),
        ];
        for (progress, want) in cases {
            assert_eq!(left(progress.as_ref(), RUNTIME), want, "{progress:?}");
        }
    }

    #[test]
    fn the_status_says_where_the_audience_stands() {
        let cases = [
            (None, RUNTIME, "Not started · 1h 39m", false),
            (
                Some(reached(0, RUNTIME, false)),
                RUNTIME,
                "Not started · 1h 39m",
                false,
            ),
            (
                Some(reached(787, RUNTIME, false)),
                RUNTIME,
                "0:13:07 watched · 1h 26m remaining",
                false,
            ),
            (
                Some(reached(1_300, 2_880, false)),
                2_880,
                "21:40 watched · 26m remaining",
                false,
            ),
            (
                Some(reached(RUNTIME, RUNTIME, true)),
                RUNTIME,
                "Watched",
                true,
            ),
        ];
        for (progress, duration, words, finished) in cases {
            assert_eq!(
                status(progress.as_ref(), None, duration, false),
                Status {
                    words: words.to_string(),
                    finished
                }
            );
        }
    }

    #[test]
    fn a_duration_the_catalog_does_not_hold_leaves_its_part_off_the_line() {
        assert_eq!(status(None, None, 0, false).words, "Not started");
        assert_eq!(
            status(Some(&reached(787, 0, false)), None, 0, false).words,
            "13:07 watched"
        );
    }

    // The middle of March 2026, so the month is the same in every zone.
    const MARCH: i64 = 1_773_662_400;

    #[test]
    fn a_finished_film_says_how_it_was_finished() {
        let done = reached(RUNTIME, RUNTIME, true);
        let cases = [
            (
                Some(Finish::Played { at: MARCH }),
                false,
                "Watched · March 2026",
            ),
            (
                Some(Finish::Played { at: MARCH }),
                true,
                "Watched together · March 2026",
            ),
            (Some(Finish::Marked), false, "Marked watched"),
            (Some(Finish::Marked), true, "Marked watched"),
            (Some(Finish::Recorded), false, "Watched"),
            (None, true, "Watched together"),
        ];
        for (finish, together, words) in cases {
            let status = status(Some(&done), finish, RUNTIME, together);
            assert_eq!(status.words, words, "{finish:?} {together}");
            assert!(status.finished);
        }
    }

    #[test]
    fn the_words_for_a_whole_audience_say_together() {
        assert_eq!(
            status(None, None, RUNTIME, true).words,
            "Not started together · 1h 39m"
        );
        assert_eq!(
            status(Some(&reached(787, RUNTIME, false)), None, RUNTIME, true).words,
            "0:13:07 watched together · 1h 26m remaining"
        );
    }

    #[test]
    fn each_person_reads_watched_a_share_or_not_started() {
        let cases = [
            (Some(1.0), true, "watched"),
            (Some(0.678), false, "68%"),
            (Some(0.001), false, "1%"),
            (Some(0.998), false, "99%"),
            (Some(0.0), false, "not started"),
            (None, false, "not started"),
        ];
        for (share, finished, words) in cases {
            assert_eq!(person(share, finished), words, "{share:?}");
        }
    }

    #[test]
    fn the_bar_draws_nothing_the_share_reached_or_the_whole_work() {
        assert_eq!(share(None), 0.0);
        assert_eq!(share(Some(&reached(0, RUNTIME, false))), 0.0);
        assert_eq!(share(Some(&reached(1_500, 6_000, false))), 0.25);
        assert_eq!(share(Some(&reached(10, RUNTIME, true))), 1.0);
    }
}
