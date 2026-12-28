// The measure of a movie page: where every block lands, and how far the
// page has scrolled to hold the block that has focus.

use iced_winit::core::font::Weight;

use super::*;
use crate::audience::Viewer;
use crate::catalog::stream::{Stream, Tracks};
use crate::catalog::{CreditSlot, Credits, FileFacts, Progress};
use crate::screens::movie::Set;
use crate::screens::stripes::Stripes;
use crate::screens::{Item, facts};
use crate::screens::{files, foot};
use crate::tracks::Preferences;

const WIDTH: f32 = 1920.0;
const HEIGHT: f32 = 1080.0;

// The frame every measure here is taken against.
pub(super) const FRAME: Rectangle = Rectangle {
    x: 0.0,
    y: 0.0,
    width: WIDTH,
    height: HEIGHT,
};

// A 720p frame, which a crowded page is taller than, so the scroll
// has something to do.
pub(super) const SHORT: f32 = 720.0;

// The two stripes of an invented title, so a crowded page carries
// every rung a press can reach.
fn stripes() -> Stripes {
    let slot = |name: &str| CreditSlot {
        name: name.to_string(),
        role: String::new(),
        contributor: format!(".contributors/{name}"),
        headshot: true,
    };
    Stripes::of(Credits {
        directors: vec![slot("A Director")],
        writers: vec![slot("A Writer")],
        cast: (1..=12)
            .map(|part| slot(&format!("Player {part}")))
            .collect(),
    })
}

// A page with everything on it: a title that wraps onto a second
// line, a tagline, a plot of four lines, a set strip, and three
// stripes of credited people.
pub(super) fn crowded(focus: Focus) -> Movie {
    Movie {
        franchises: crate::screens::franchise::strips::Strips::default(),
        like: None,
        more: None,
        library: "screening/films".into(),
        id: "one".into(),
        title: "A Long Title That Wraps Onto Two".into(),
        logo: String::new(),
        backdrop: "backdrop.jpg".into(),
        trailer: true,
        duration: 6_730,
        facts: "1994 · 1h 52m · PG · Drama, Mystery".into(),
        ratings: ratings::scores(&[
            ("imdb".to_string(), 6.5),
            ("metacritic".to_string(), 80.0),
            ("tomatometerallcritics".to_string(), 83.0),
        ]),
        tagline: "One line of it, and a few more words after that.".into(),
        plot: "word ".repeat(120),
        stripes: stripes(),
        foot: foot::Foot::of(&["A Studio".to_string()], &[]),
        files: files::Files::of(
            &[(
                FileFacts {
                    path: "One/One.mkv".into(),
                    role: "primary".into(),
                    kind: "video".into(),
                    width: 1_920,
                    height: 804,
                    size_bytes: 4_200_000_000,
                    ..FileFacts::default()
                },
                Tracks {
                    streams: vec![Stream {
                        kind: "audio".into(),
                        codec: "ac3".into(),
                        language: "eng".into(),
                        ..Stream::default()
                    }],
                    beside: Vec::new(),
                },
            )],
            Some("One/One.mkv"),
            &Preferences::default(),
        ),
        progress: None,
        group: None,
        finish: None,
        people: Vec::new(),
        told: Default::default(),
        weight: Weight::Normal,
        via: None,
        line: None,
        set: Some(Set {
            id: "set:films".into(),
            heading: "The Set".into(),
            members: vec![Item {
                art_library: String::new(),
                episode: None,
                library: "default/films".into(),
                kind: "movies".into(),
                id: "one".into(),
                name: "Film one".into(),
                released: "1999".into(),
                score: None,
                caption: "Film one".into(),
                fitted: "Film one".into(),
                line: facts::Line::of(&["Film one"]),
                under: String::new(),
                under_fitted: String::new(),
                tagline: false,
                art: String::new(),
                tiles: Vec::new(),
                new: 0,
                progress: None,
                reached: Default::default(),
                franchise: None,
                aside: false,
                by: Vec::new(),
                matched: false,
                said: None,
            }],
            current: 0,
        }),
        focus,
        scroll: crate::motion::Glide::still(0.0),
        rows: crate::motion::Rows::default(),
    }
}

fn blocks(movie: &Movie) -> Blocks {
    Blocks::of(movie, FRAME)
}

// The top of the first row, the block the button row's own block stands
// over.
fn first_top(movie: &Movie) -> f32 {
    blocks(movie).stripes[0].top
}

#[test]
fn the_first_row_keeps_its_place_in_every_state_of_the_film() {
    let plain = crowded(Focus::Buttons(0));
    let started = Progress {
        position: 900,
        duration: 6_720,
        ..Progress::default()
    };
    let finished = Progress {
        finished: true,
        ..Progress::default()
    };
    for progress in [started, finished] {
        let reached = Movie {
            progress: Some(progress.clone()),
            group: Some(progress),
            ..crowded(Focus::Buttons(0))
        };
        assert_eq!(first_top(&reached), first_top(&plain));
    }
}

// Four people take the status to a second line, and the heading of the first
// row stands clear of that line.
#[test]
fn a_status_of_two_lines_keeps_its_distance_from_the_first_heading() {
    let viewer = |name: &str| Viewer {
        name: name.to_string(),
        ..Viewer::default()
    };
    let people = ["ann", "ben", "cal", "dee"].map(|name| (viewer(name), "not started".to_string()));
    let mut movie = crowded(Focus::Buttons(0));
    movie.people = people.to_vec();
    let marks = movie.drawn_marks();
    let status = movie.status();
    let line = status_line(&movie, &status, &marks, None, "");
    let blocks = blocks(&movie);
    let foot = blocks.buttons.top + buttons::HEIGHT + line.height();
    assert!(line.height() > STATUS_HEIGHT);
    assert!(first_top(&movie) - foot >= 24.0, "{foot}");
}

// The ground scrolls with the page, a little faster, so its art is gone when
// the first row comes to rest under the clock.
#[test]
fn the_art_has_left_the_frame_when_the_first_row_comes_to_rest() {
    let rise = |focus, share: f32| {
        let movie = crowded(focus);
        let blocks = blocks(&movie);
        blocks.rise(blocks.scroll(&movie, HEIGHT) * share, HEIGHT)
    };
    assert_eq!(rise(Focus::Buttons(0), 1.0), 0.0);
    assert!(rise(Focus::Stripe(0, 0), 1.0) >= 750.0);
    let half = rise(Focus::Stripe(0, 0), 0.5);
    assert!(
        (half - rise(Focus::Stripe(0, 0), 1.0) / 2.0).abs() < 0.01,
        "{half}"
    );
}

// The blocks of a film with a tagline and a plot of four lines follow one
// another with the page's own spaces, and leave the first row the lower part
// of a 1080 frame.
#[test]
fn every_block_stands_a_space_under_the_one_before_it() {
    let blocks = blocks(&crowded(Focus::Buttons(0)));
    assert_eq!(blocks.plot.height, text::height(4, look::PLOT));
    let tops = [
        (blocks.title, LOGO_TOP),
        (blocks.facts, FACTS_TOP),
        (blocks.ratings, blocks.facts.bottom() + GAP),
        (blocks.tagline, blocks.ratings.bottom() + GAP),
        (blocks.plot, blocks.tagline.bottom() + GAP),
        (blocks.buttons, blocks.plot.bottom() + ROW_LEAD),
        (
            blocks.stripes[0],
            (blocks.buttons.bottom() + STATUS_TAIL).max(ROWS_TOP),
        ),
    ];
    for (block, top) in tops {
        assert!((block.top - top).abs() < 0.01, "{block:?} at {top}");
    }
    assert!(blocks.title.bottom() < FACTS_TOP);
    assert!(blocks.stripes[0].bottom() <= HEIGHT);
}

#[test]
fn a_film_with_little_text_keeps_its_first_row_under_the_art() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.plot = String::new();
    movie.tagline = String::new();
    assert_eq!(first_top(&movie), ROWS_TOP);
}

#[test]
fn the_marks_show_the_page_from_its_top() {
    let movie = crowded(Focus::Marks(0));
    assert_eq!(blocks(&movie).scroll(&movie, HEIGHT), 0.0);
}

#[test]
fn a_crowded_page_is_longer_than_a_short_frame() {
    assert!(blocks(&crowded(Focus::Buttons(0))).content > SHORT);
}

#[test]
fn the_focused_stripe_is_in_view_and_the_page_scrolls_to_reach_it() {
    let mut offsets = Vec::new();
    for stripe in 0..2 {
        let movie = crowded(Focus::Stripe(stripe, 0));
        let blocks = blocks(&movie);
        let offset = blocks.scroll(&movie, SHORT);
        let block = blocks.stripes[stripe];
        assert!(block.top - offset >= VIEWPORT_TOP, "{block:?} at {offset}");
        assert!(block.bottom() - offset <= SHORT, "{block:?} at {offset}");
        offsets.push(offset);
    }
    assert!(offsets[0] > 0.0);
    assert!(offsets[1] > offsets[0]);
}

#[test]
fn the_strip_is_in_view_on_a_short_frame_while_it_has_focus() {
    let movie = crowded(Focus::Strip(0));
    let blocks = blocks(&movie);
    let offset = blocks.scroll(&movie, SHORT);
    let strip = blocks.strip.expect("the crowded page holds a set");
    assert!(strip.top - offset >= VIEWPORT_TOP);
    assert!(strip.bottom() - offset <= SHORT);
}

// A scrolled page shows its blocks from the line every wall's rows start
// under, so no headshot or poster rests under the strip's clock.
#[test]
fn the_top_of_every_focused_row_rests_at_one_line_at_any_height() {
    for height in [HEIGHT, SHORT] {
        for focus in [Focus::Strip(0), Focus::Stripe(0, 0), Focus::Stripe(1, 0)] {
            let movie = crowded(focus);
            let blocks = blocks(&movie);
            let offset = blocks.scroll(&movie, height);
            let block = match focus {
                Focus::Stripe(stripe, _) => blocks.stripes[stripe],
                _ => blocks.strip.expect("the crowded page holds a set"),
            };
            assert!(
                (block.top - offset - REST).abs() < 0.01,
                "{focus:?} at {height}: {block:?} at {offset}"
            );
        }
    }
}

// At rest the page draws from the top of the frame, so the logo keeps
// its place beside the clock. As the page scrolls, the top edge of what it
// shows moves down with the scroll until it reaches the line under the
// strip, and holds there.
#[test]
fn the_page_shows_from_the_top_at_rest_and_from_under_the_strip_once_scrolled() {
    let cases = [
        (0.0, 0.0),
        (VIEWPORT_TOP / 2.0, VIEWPORT_TOP / 2.0),
        (VIEWPORT_TOP, VIEWPORT_TOP),
        (VIEWPORT_TOP * 4.0, VIEWPORT_TOP),
    ];
    for (offset, top) in cases {
        let shown = shown(FRAME, offset);
        assert_eq!((shown.x, shown.width), (0.0, WIDTH), "{offset}");
        assert_eq!(shown.y, top, "{offset}");
        assert_eq!(shown.y + shown.height, HEIGHT, "{offset}");
    }
}

// The marks under the bar have plates, so a page that cuts through them
// leaves a dark line over the row.
#[test]
fn nothing_of_the_marks_shows_over_the_first_row_once_it_rests() {
    let movie = crowded(Focus::Stripe(0, 0));
    let blocks = blocks(&movie);
    let offset = blocks.scroll(&movie, HEIGHT);
    assert!(blocks.buttons.bottom() - offset < VIEWPORT_TOP);
}

#[test]
fn the_line_a_scrolled_page_shows_under_clears_the_strip() {
    use crate::views::clock;
    const { assert!(VIEWPORT_TOP < REST) };
    assert!(VIEWPORT_TOP >= clock::middle() + clock::BOX / 2.0);
}

#[test]
fn the_set_strip_takes_the_height_of_a_strip_of_cards() {
    let blocks = blocks(&crowded(Focus::Strip(0)));
    let strip = blocks.strip.expect("the crowded page holds a set");
    assert_eq!(strip.height, strip::height(card::LINES));
    assert!(strip.height > strip::height(1));
}

#[test]
fn the_buttons_show_the_page_from_its_top() {
    let movie = crowded(Focus::Buttons(0));
    assert_eq!(blocks(&movie).scroll(&movie, HEIGHT), 0.0);
}

#[test]
fn a_page_that_credits_nobody_puts_its_set_where_the_people_were() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.stripes = Stripes::default();
    let strip = blocks(&movie).strip.expect("the crowded page holds a set");
    assert_eq!(strip.top, first_top(&crowded(Focus::Buttons(0))));
}

#[test]
fn every_stripe_stands_a_lead_under_the_block_over_it() {
    let movie = crowded(Focus::Buttons(0));
    let blocks = blocks(&movie);
    assert_eq!(
        blocks.stripes[1].top,
        blocks.stripes[0].bottom() + STRIPE_LEAD
    );
}

#[test]
fn a_movie_that_credits_nobody_and_holds_no_file_ends_at_its_strip() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.stripes = Stripes::default();
    movie.foot = foot::Foot::default();
    movie.files = files::Files::default();
    let blocks = blocks(&movie);
    assert!(blocks.stripes.is_empty());
    assert_eq!(blocks.foot.height, 0.0);
    assert_eq!(blocks.files.height, 0.0);
    assert_eq!(
        blocks.content,
        blocks.strip.expect("the crowded page holds a set").bottom() + FOOT
    );
}

#[test]
fn the_foot_follows_the_last_row_and_keeps_the_page_s_foot_margin() {
    let movie = crowded(Focus::Buttons(0));
    let blocks = blocks(&movie);
    let last = blocks.strip.expect("the crowded page holds a set");
    assert_eq!(blocks.foot.top, last.bottom() + STRIPE_LEAD);
    assert_eq!(
        blocks.foot.height,
        movie.foot.height(screen::region(FRAME).width, movie.weight)
    );
}

// A film in no set draws More like this under its last stripe, and the
// studios follow the strip.
#[test]
fn the_more_like_this_strip_follows_the_stripes_and_the_studios_follow_it() {
    let mut movie = crowded(Focus::Like(0));
    movie.set = None;
    movie.like = crate::screens::movie::alike::Like::of(vec![crate::catalog::Alike {
        slot: crate::catalog::Slot {
            library: "screening/films".into(),
            kind: "movies".into(),
            id: "two".into(),
            ..crate::catalog::Slot::default()
        },
        score: 3,
        rating: 0.0,
        shared: Vec::new(),
    }]);
    let blocks = blocks(&movie);
    let last = blocks.stripes.last().expect("the crowded page credits");
    let like = blocks.like.expect("the page draws the strip");
    assert_eq!(like.top, last.bottom() + STRIPE_LEAD);
    assert_eq!(like.height, strip::height(card::LINES));
    assert_eq!(blocks.foot.top, like.bottom() + STRIPE_LEAD);

    let offset = blocks.scroll(&movie, SHORT);
    assert!(like.bottom() - offset <= SHORT);
    let marked = movie.marked(area(0.0, 0.0, WIDTH, SHORT));
    assert!(marked.is_some_and(|around| around.y >= like.top - offset));
}

// One film like the crowded one, for its More like this strip.
fn like() -> Option<crate::screens::movie::alike::Like> {
    crate::screens::movie::alike::Like::of(vec![crate::catalog::Alike {
        slot: crate::catalog::Slot {
            library: "screening/films".into(),
            kind: "movies".into(),
            id: "two".into(),
            ..crate::catalog::Slot::default()
        },
        score: 3,
        rating: 0.0,
        shared: Vec::new(),
    }])
}

// A studio that made twelve more films, for the More from strip.
fn more() -> Option<foot::more::More> {
    let titles = (0..12)
        .map(|number| crate::catalog::Slot {
            library: "screening/films".into(),
            kind: "movies".into(),
            id: format!("made:{number}"),
            ..crate::catalog::Slot::default()
        })
        .collect();
    foot::more::More::of(
        vec![crate::catalog::Studio {
            name: "A Studio".into(),
            titles,
        }],
        &Default::default(),
    )
}

// More from follows More like this, and the studios that stay names
// follow it.
#[test]
fn the_more_from_strip_follows_more_like_this_and_the_studios_follow_it() {
    let mut movie = crowded(Focus::More(0));
    movie.set = None;
    movie.like = like();
    movie.more = more();
    let blocks = blocks(&movie);
    let like = blocks.like.expect("the page draws More like this");
    let more = blocks.more.expect("the page draws More from");
    assert_eq!(more.top, like.bottom() + STRIPE_LEAD);
    assert_eq!(more.height, strip::height(card::LINES));
    assert_eq!(blocks.foot.top, more.bottom() + STRIPE_LEAD);
}

// A page whose one studio drew the strip ends at the strip's foot, with
// no production line under it.
#[test]
fn a_page_whose_studio_line_is_empty_ends_after_the_more_from_strip() {
    let mut movie = crowded(Focus::More(0));
    movie.foot = foot::Foot::of(&[], &[]);
    movie.files = files::Files::default();
    movie.more = more();
    let blocks = blocks(&movie);
    let more = blocks.more.expect("the page draws More from");
    assert_eq!(blocks.content, more.bottom() + FOOT);
}

// More like this, every slot of More from, and the studios on the foot
// scroll like every other row, so focus on any of them rests under the
// strip's line.
#[test]
fn focus_on_the_strips_of_the_foot_and_on_a_studio_rests_under_the_strip() {
    let see_all = more().expect("the studio made enough").count() - 1;
    for height in [HEIGHT, SHORT] {
        for focus in [
            Focus::Like(0),
            Focus::More(0),
            Focus::More(see_all),
            Focus::Studio(0),
        ] {
            let mut movie = crowded(focus);
            movie.set = None;
            movie.like = like();
            movie.more = more();
            let frame = area(0.0, 0.0, WIDTH, height);
            let marked = movie.marked(frame).expect("the page marks the focus");
            assert!(
                marked.y >= VIEWPORT_TOP,
                "{focus:?} at {height}: {marked:?}"
            );
            assert!(marked.y + marked.height <= height, "{focus:?} at {height}");
            assert!(marked.x + marked.width <= WIDTH, "{focus:?} at {height}");
        }
    }
}

#[test]
fn the_files_section_follows_the_studios_and_ends_the_page() {
    let movie = crowded(Focus::Buttons(0));
    let blocks = blocks(&movie);
    assert_eq!(blocks.files.top, blocks.foot.bottom() + FILES_LEAD);
    assert_eq!(blocks.files.height, movie.files.height());
    assert_eq!(blocks.content, blocks.files.bottom() + FOOT);
}

#[test]
fn a_movie_with_studios_and_no_file_ends_at_its_studios() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.files = files::Files::default();
    let blocks = blocks(&movie);
    assert_eq!(blocks.content, blocks.foot.bottom() + FOOT);
}

// A studio is the last stop of the page. In a frame too short to show the
// studios and the files under the last row, the page goes on to the studios,
// and the outline goes around the name where the foot draws it.
#[test]
fn the_outline_goes_around_the_focused_studio_at_the_top_of_a_short_page() {
    let movie = crowded(Focus::Studio(0));
    let (blocks, offset) = placed(&movie, area(0.0, 0.0, WIDTH, SHORT));
    let region = screen::region(FRAME);
    let name = movie.foot.placed(
        Point::new(region.x, blocks.foot.top - offset),
        region.width,
        movie.weight,
    )[0];
    assert_eq!(offset, blocks.foot.top - REST);
    assert_eq!(
        movie.marked(area(0.0, 0.0, WIDTH, SHORT)),
        Some(crate::views::marked(name))
    );
    assert!(name.y + name.height <= SHORT);
}

// The same page in semibold, whose studio's name is wider.
#[test]
fn the_outline_is_as_wide_as_the_studio_s_name_in_the_weight_of_the_page() {
    for weight in [Weight::Normal, Weight::Semibold] {
        let mut movie = crowded(Focus::Studio(0));
        movie.weigh(weight);
        let outline = movie.marked(FRAME).expect("a studio has focus");
        let name = text::measured("A Studio", Typeface::upright(foot::PRODUCTION, weight));
        assert_eq!(
            outline.width,
            crate::views::marked(area(0.0, 0.0, name, 0.0)).width
        );
    }
}

// Fifteen names fill one line in the regular face and start a second one in
// semibold, so the block of the studios is a line taller there.
#[test]
fn the_last_studio_stands_inside_its_block_in_the_weight_of_the_page() {
    let mut movie = crowded(Focus::Studio(14));
    movie.foot = foot::Foot::of(&vec!["A Studio".to_string(); 15], &[]);
    movie.weigh(Weight::Semibold);
    let blocks = blocks(&movie);
    let last = studio(&movie, &blocks, FRAME, 0.0).expect("the last studio");
    assert!(last.y > blocks.foot.top);
    let past = last.y + last.height - blocks.foot.bottom();
    assert!(past < 0.01, "{past} past the block");
}

// The plot takes three lines in the regular face and four in semibold, so the
// buttons under it go down by one line.
#[test]
fn the_buttons_stand_under_the_plot_in_the_weight_of_the_page() {
    let lines =
        |plot: &str, weight| text::lines(plot, Typeface::upright(look::PLOT, weight), COLUMN);
    let plot = (1..)
        .map(|words| "a ".repeat(words))
        .find(|plot| lines(plot, Weight::Semibold) > 3)
        .expect("a plot of four lines in semibold");
    assert_eq!(lines(&plot, Weight::Normal), 3);
    let mut movie = Movie {
        plot,
        ..crowded(Focus::Buttons(0))
    };
    let regular = blocks(&movie);
    movie.weigh(Weight::Semibold);
    let semibold = blocks(&movie);
    assert_eq!(regular.plot.height, text::height(3, look::PLOT));
    assert_eq!(semibold.plot.height, text::height(4, look::PLOT));
    let moved = semibold.buttons.top - regular.buttons.top;
    let line = text::height(4, look::PLOT) - text::height(3, look::PLOT);
    assert!((moved - line).abs() < 0.01, "{moved} for a line of {line}");
}

#[test]
fn the_row_names_when_its_first_button_would_end() {
    use crate::catalog::Progress;
    use crate::clock::Time;
    let now = Time {
        hour: 20,
        minute: 0,
    };
    let mut movie = crowded(Focus::Buttons(0));
    assert_eq!(movie.ends(now), "ends 9:52 pm");
    movie.progress = Some(Progress {
        position: 3_600,
        duration: 6_730,
        ..Progress::default()
    });
    assert_eq!(movie.ends(now), "ends 8:52 pm");
    movie.duration = 0;
    movie.progress = None;
    assert_eq!(movie.ends(now), "");
}

#[test]
fn the_title_keeps_its_place_at_any_height() {
    let movie = crowded(Focus::Buttons(0));
    for height in [HEIGHT, SHORT] {
        let frame = Rectangle { height, ..FRAME };
        assert_eq!(Blocks::of(&movie, frame).title.top, LOGO_TOP);
    }
}

#[test]
fn a_movie_reserves_the_box_of_its_logo_whether_or_not_it_has_one() {
    for logo in ["logo.png", ""] {
        let mut movie = crowded(Focus::Buttons(0));
        movie.logo = logo.into();
        assert_eq!(blocks(&movie).title.height, LOGO_HEIGHT);
    }
}

#[test]
fn the_ratings_line_sits_under_the_facts_line() {
    let blocks = blocks(&crowded(Focus::Buttons(0)));
    assert_eq!(blocks.ratings.height, ratings::HEIGHT);
    assert_eq!(blocks.ratings.top, blocks.facts.bottom() + GAP);
    assert_eq!(blocks.tagline.top, blocks.ratings.bottom() + GAP);
}

#[test]
fn a_movie_with_no_score_takes_no_ratings_line() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.ratings = Vec::new();
    let blocks = blocks(&movie);
    assert_eq!(blocks.ratings.height, 0.0);
    assert_eq!(blocks.tagline.top, blocks.ratings.top);
}

#[test]
fn a_line_the_movie_does_not_carry_takes_no_height_and_no_gap() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.tagline = String::new();
    let blocks = blocks(&movie);
    assert_eq!(blocks.tagline.height, 0.0);
    assert_eq!(blocks.tagline.top, blocks.plot.top);
}

// A film with a start to resume, and a trailer or a line past its first
// hour, draws the widest row, and it ends before the art. The mark then has no
// room on the row and goes under the bar.
#[test]
fn the_widest_playback_row_fits_and_leaves_its_mark_to_the_line_under_it() {
    use crate::screens::movie::row::Button;
    let movie = crowded(Focus::Buttons(0));
    let mark = &movie.drawn_marks()[0];
    for last in [Button::Trailer, Button::From(7_037)] {
        let buttons = [Button::Resume, Button::StartOver, last];
        assert!(row::reach(&buttons) - buttons::GAP <= ROW_WIDTH, "{last:?}");
        assert!(!holds(&buttons, mark), "{last:?}");
    }
    assert!(holds(&[Button::Play, Button::Trailer], mark));
}

// The mark that marks the film watched is on the row, so left and right reach
// it as a person sees it.
#[test]
fn right_from_the_last_button_reaches_the_mark_beside_it_and_left_returns() {
    let mut catalog = crate::sample::Catalog;
    let mut movie = crowded(Focus::Buttons(1));
    movie.key("right", &mut catalog);
    assert_eq!(movie.focus, Focus::Marks(0));
    let mark = movie.marked(FRAME).expect("the mark has focus");
    movie.key("left", &mut catalog);
    assert_eq!(movie.focus, Focus::Buttons(1));
    let button = movie.marked(FRAME).expect("the button has focus");
    assert!((mark.center_y() - button.center_y()).abs() < 1e-3);
    assert!(mark.x > button.x + button.width - 2.0 * crate::views::REACH);
}

// The logo at the left and the clock at the right are on one line, as the
// heading of a wall and the clock are.
#[test]
fn the_logo_stands_on_the_line_of_the_clock() {
    let title = blocks(&crowded(Focus::Buttons(0))).title;
    assert_eq!(
        title.top + title.height / 2.0,
        crate::views::clock::middle()
    );
}

// A film with no set, no cast, and no related row.
fn bare(focus: Focus) -> Movie {
    Movie {
        set: None,
        stripes: Default::default(),
        ..crowded(focus)
    }
}

#[test]
fn the_foot_of_a_film_with_no_rows_starts_where_the_art_ends() {
    let named = blocks(&bare(Focus::Buttons(0)));
    assert_eq!(named.foot.top, 750.0);

    let mut unnamed = bare(Focus::Buttons(0));
    unnamed.foot = foot::Foot::default();
    assert_eq!(blocks(&unnamed).files.top, 750.0);
}

#[test]
fn the_page_of_a_film_with_no_rows_scrolls_to_its_studios() {
    let movie = bare(Focus::Studio(0));
    let blocks = blocks(&movie);
    let offset = blocks.scroll(&movie, SHORT);
    assert!(offset > 0.0);
    assert!(blocks.foot.top - offset >= VIEWPORT_TOP);
    assert!(blocks.foot.bottom() - offset <= SHORT);
}

// The people are the row that most films have, so they are always the first
// one, and a film's page starts with a full row.
#[test]
fn the_rows_stand_in_one_order_with_the_people_first() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.like = like();
    movie.more = more();
    let blocks = blocks(&movie);
    let mut tops: Vec<f32> = blocks.stripes.iter().map(|row| row.top).collect();
    tops.extend(blocks.strip.map(|row| row.top));
    tops.extend(blocks.franchises.iter().map(|row| row.top));
    tops.extend(blocks.like.map(|row| row.top));
    tops.extend(blocks.more.map(|row| row.top));
    assert!(tops.len() >= 5);
    assert!(tops.is_sorted(), "{tops:?}");
}

// A tagline can be a sentence or two. The plot gives up the lines it takes, so
// the text of a page is never taller than one with a short tagline.
#[test]
fn a_long_tagline_takes_the_lines_it_draws_and_the_plot_gives_them_up() {
    let mut movie = crowded(Focus::Buttons(0));
    movie.plot = "A long line of the plot with many words in it. ".repeat(12);
    let short = blocks(&movie);
    movie.tagline = "A boy in a small town had very big dreams, and in the \
                     biggest of them all he never once thought it would be him."
        .into();
    let long = blocks(&movie);
    assert_eq!(long.tagline.height, text::height(2, look::TAGLINE));
    assert_eq!(long.plot.top, long.tagline.bottom() + GAP);
    assert!((long.plot.bottom() - short.plot.bottom()).abs() < 0.01);
}
