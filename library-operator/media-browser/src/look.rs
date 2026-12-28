// The liken look in one place. Every view reads its colors and its measures
// from here, so a change to either lands in one file.
//
// The colors are the brand's, through the liken-iced crate, which parses them
// out of liken.css. Its `screen` module also has the measures and the colors
// that this browser shares with the idle screen. The measures below are the
// browser's own: sizes for a person reading from a couch, which no stylesheet
// for a page states.

use iced_winit::core::Color;
use liken_iced::{palette, screen};

mod ink;
mod pen;

pub use ink::Ink;
pub use pen::{Pen, Typeface};

/// The ground the client fills. It is the clear color of every frame and every
/// capture.
///
/// The ground is black rather than the brand's `--page`, because the browser
/// shares one output with a film. A film's black and the browser's black have
/// to be the same black, or the panel shows a seam where one ends.
pub const BACKGROUND: Color = Color::BLACK;

use liken_iced::screen::{muted, text, track};

/// The color of the part under a name in a stripe: the muted ink at a
/// lower opacity, so a character's name reads as an aside to the
/// person's.
fn faint() -> Color {
    Color { a: 0.72, ..muted() }
}

/// The accent that marks focus. It is also the fill of a bar, the way the
/// other screens draw one.
use liken_iced::screen::fill as accent;

/// The thin line under a block's heading and between the groups of a
/// table, the dark scheme's `--rule`, the color a page draws a table's
/// borders in.
fn rule() -> Color {
    palette::dark().rule
}

/// The fill of a placeholder art slot and a focused row's ground: the
/// dark scheme's `--page`, slightly lighter than the black ground.
pub fn slot() -> Color {
    palette::dark().page
}

/// The part nobody has watched of a bar along the foot of a picture on a
/// title's page. It is dark and opaque, and light enough to show on a dark
/// page.
pub const PICTURE_TRACK: Color = Color::from_rgb8(0x3c, 0x3f, 0x46);

/// The fill the person picker draws over the whole screen. It is nearly
/// opaque, because the picker is a modal question and the screen behind it
/// must not compete with it.
pub fn picker_shade() -> Color {
    Color::from_rgba(0.0, 0.0, 0.0, 0.96)
}

/// The opacity art draws at where a screen drew it but the person did not
/// choose it, such as the siblings in a set strip. The dim is the image's
/// own opacity and not a veil over it, because a veil is a fill and a fill
/// draws under every image of its layer.
///
/// `liken_iced::screen::DIM` is a lower opacity, for text. The person picker
/// draws the name of a part that is away with that one.
pub const DIM: f32 = 0.42;

/// The width of the stroke that marks focus, in logical pixels, thick
/// enough to read from a couch and thin enough that the art it frames
/// stays the larger thing.
pub const MARK: f32 = 4.0;

/// The space between the art and the inner edge of the focus stroke, so
/// the stroke frames the art and does not touch it.
pub const MARK_GAP: f32 = 4.0;

/// The color of the focus stroke and of the underline that marks the
/// current member of a strip: the accent, a little translucent, so the
/// art shows through it.
fn mark() -> Color {
    Color {
        a: 0.75,
        ..accent()
    }
}

/// The quiet words on a plate of the slot color, such as a mark at rest.
pub const ON_PLATE: Color = Color::from_rgb8(0xc9, 0xcd, 0xd2);

/// The fill of a small plate over art or over black, such as a bar of a wall's
/// rail. It is nearly opaque, so the words on it read over any art.
pub fn plate() -> Color {
    Color::from_rgba(0.0, 0.0, 0.0, 0.9)
}

/// One step of the type scale. Every line of text the browser draws is at
/// one of these five sizes, in logical pixels, so two kinds of text
/// either differ by a step a person sees from a couch or match.
///
/// The smallest step is the floor. It is the smallest type the player's
/// overlay draws: a line box of 28 rows through the face's metric, 21
/// pixels. So no text in the browser is smaller than the text a person
/// reads over a film.
///
/// The clock and the person picker keep their own sizes, because each
/// matches a line box that the player and the idle screen draw at, and
/// `views::clock` and `screens::audience::identity` state them.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Step {
    /// A page's title where the item has no logo.
    Display,
    /// A title inside a header of a fixed height.
    Title,
    /// What a person reads on a page: the plot, the facts, the buttons.
    Body,
    /// The first line under a card, and the heading over a strip.
    Label,
    /// The second line under a card, and the names under a headshot.
    Caption,
}

impl Step {
    /// The five steps, from the largest to the floor.
    pub const SCALE: [Step; 5] = [
        Step::Display,
        Step::Title,
        Step::Body,
        Step::Label,
        Step::Caption,
    ];

    /// The step's size in logical pixels.
    pub const fn size(self) -> f32 {
        match self {
            Step::Display => 54.0,
            Step::Title => 39.0,
            Step::Body => 25.0,
            Step::Label => 22.0,
            Step::Caption => screen::TINY,
        }
    }
}

// The roles below name what a size is for. Each role is a step of the
// scale and never a number of its own, so a change to the scale reaches
// every role.

/// The size of the focused title's name under its poster, the name of a
/// screen in its band, and the words in the search field.
pub const NAME: f32 = Step::Body.size();

/// The size of the one line under every slot of a wall, and of the first
/// line under a card.
pub const CAPTION: f32 = Step::Label.size();

/// The size of the second line under a card, and of the two lines under
/// a headshot in a stripe.
pub const FACE: f32 = Step::Caption.size();

/// The size of a page's title, where the item has no logo.
pub const TITLE: f32 = Step::Display.size();

/// The size of a page's facts line.
pub const FACTS: f32 = Step::Body.size();

/// The size of a page's tagline.
pub const TAGLINE: f32 = Step::Body.size();

/// The size of a page's plot.
pub const PLOT: f32 = Step::Body.size();

/// The size of the word in a button.
pub const BUTTON: f32 = Step::Body.size();

/// The size of the status beside a page's playback buttons and of the
/// words in a mark: a step under a button's word, so the line reads after
/// the row.
pub const STATUS: f32 = Step::Label.size();

/// The size of the heading over a strip, over a stripe, and over a season's
/// divider.
pub const HEADING: f32 = Step::Label.size();

/// The size of the word in a control of a wall's band and in a key of the
/// search grid.
pub const CONTROL: f32 = Step::Caption.size();

/// The size of a score on the ratings line.
pub const SCORE: f32 = Step::Body.size();

/// The size of the number in the volume row.
pub const ROW_NAME: f32 = Step::Body.size();

/// The size of secondary text: details and placeholder titles.
pub const DETAIL: f32 = Step::Caption.size();

/// The size of a run's name beside its line on a franchise's metro strip.
pub const RUN_NAME: f32 = Step::Caption.size();

/// How long the page takes to leave when a person chooses a title, in
/// seconds. The mark fades in over the same span.
pub const DEPARTURE: f64 = 0.4;

/// How long the page takes to return, in seconds, and the mark to fade
/// out: the same span as the way out, so the two read as one motion.
pub const RETURN: f64 = 0.4;

/// How bright the room is with the lights down, as a share of full. It
/// is dark and not black, so the page under a fading film reads as a
/// room with the lights down and not as a dead screen. Tuned by eye, to
/// an eighth of full. An eighth and its distance from full are both
/// exact in binary, so a level built from either lands on this floor
/// and on full to the last bit.
pub const LIGHTS_FLOOR: f32 = 0.125;

/// How long the room takes to reach the floor, in seconds, from the
/// second the `Player` moves off `Idle`. Tuned by eye against the 600 ms
/// the film's surface fades in over.
pub const LIGHTS_DOWN: f64 = 1.2;

/// How long the room takes to come back to full, in seconds. It is
/// shorter than the way down and shorter than `RETURN`, so the page is
/// most of the way up as the last of the film goes. Tuned by eye.
pub const LIGHTS_UP: f64 = 0.3;

/// How long the room takes to come back up onto a pale page, in seconds. A
/// white page that came up as fast as `LIGHTS_UP` after a dark film would
/// flash.
pub const LIGHTS_UP_PALE: f64 = 0.9;

/// How long a page whose ground is on its way stays black before it draws
/// its words in light ink, in seconds. Most grounds land sooner, and a page
/// that drew at once would turn its words from light to dark.
pub const WORDS_AFTER: f64 = 0.4;

/// How long a page takes to rise out of black when its ground lands after a
/// wait, in seconds.
pub const RISE: f64 = 0.3;

/// How long the focus outline takes to glide from the slot focus left to
/// the slot focus moved to, in seconds. All four edges move together, so
/// the outline slides and changes size on the way, and arrives in one
/// piece. It is short, because from a couch the eye follows the press to
/// the next slot at once, and an outline that arrives late reads as a slow
/// remote.
pub const GLIDE: f64 = 0.11;

/// How long a row or a wall takes to scroll to the place a press moves it
/// to, in seconds. It is the outline's glide, so the row lands as the
/// outline does and the two read as one motion.
pub const SCROLL: f64 = GLIDE;

/// The shortest share of its length a motion runs at while a key is held.
/// A remote repeats a held key faster than `GLIDE`, so each length then
/// shrinks to the time between two presses and the outline never falls
/// behind the remote. It stops at a third, because a motion shorter than
/// that is a jump of a frame or two.
pub const HELD_FLOOR: f64 = 1.0 / 3.0;

/// How long focus rests after the last motion ends before the outline
/// starts to breathe, in seconds. A person who reads a card for this long
/// has stopped pressing, and the breath shows where focus is without a
/// press.
pub const BREATH_DELAY: f64 = 3.0;

/// How long one breath of the outline takes, in seconds: from the mark's
/// color up to the breath's peak and back. It is slow, so the change reads
/// as light and not as a blink.
pub const BREATH: f64 = 3.6;

/// How often a breath starts while focus rests, in seconds. The outline
/// stays still for the rest of each period, so a resting screen draws
/// frames for about a third of the time.
pub const BREATH_EVERY: f64 = 10.0;

/// How long the outline takes to return from a breath to the mark's color
/// when a press arrives, in seconds. It is short, so the press is what the
/// eye sees and not the end of the breath.
pub const BREATH_RELEASE: f64 = 0.08;

/// How far the breath's peak lifts the accent toward the text color. The
/// full accent is only a little brighter than the mark, which is the accent
/// at 0.75 opacity, so a breath that stopped at the accent would change the
/// stroke too little to see from a couch. Halfway to the text color keeps
/// the hue green and makes the change easy to see.
pub const BREATH_LIFT: f32 = 0.5;

/// The color of the focus outline at the top of a breath: the accent,
/// opaque, lifted toward the text color by `BREATH_LIFT`.
fn breath_peak() -> Color {
    mixed(accent(), text(), BREATH_LIFT)
}

/// The color of the focus outline at this point of a breath, from 0 at the
/// mark's color of this ink to 1 at the breath's peak. Only the color
/// changes.
pub fn breathed(ink: &Ink, level: f32) -> Color {
    mixed(ink.mark, ink.breath, level.clamp(0.0, 1.0))
}

// The color this share of the way from one color to another, opacity
// included.
fn mixed(from: Color, to: Color, share: f32) -> Color {
    let at = |a: f32, b: f32| a + (b - a) * share;
    Color {
        r: at(from.r, to.r),
        g: at(from.g, to.g),
        b: at(from.b, to.b),
        a: at(from.a, to.a),
    }
}

// The career axis of a person's page draws in two inks, the bright one and
// the muted one, each at an opacity that ranks one mark against another:
// the credits stand out from the line, and the line from what came after
// the death.

/// The axis line, which the credits stand on.
pub fn axis_line() -> Color {
    Color { a: 0.45, ..muted() }
}

/// The axis line after a death inside the span, dimmer than the line of
/// the life.
pub fn axis_after_death() -> Color {
    Color { a: 0.2, ..muted() }
}

/// A decade tick of the axis.
pub fn axis_tick() -> Color {
    Color { a: 0.6, ..muted() }
}

/// The tick of a death inside the span, brighter than a decade's, because
/// it marks an event and not a date.
pub fn death_tick() -> Color {
    Color { a: 0.8, ..muted() }
}

/// The part of the axis line under the years the row of posters shows.
pub fn axis_window() -> Color {
    Color { a: 0.6, ..text() }
}

/// The bar of a series that still runs.
pub fn axis_run() -> Color {
    Color { a: 0.6, ..muted() }
}

/// The frame of a year's bar, which shows a year nobody has seen.
pub fn bar_frame() -> Color {
    Color { a: 0.7, ..muted() }
}

/// The part of a year's bar for the credits that some of the people at
/// the screen have seen, under the bright ink that marks what everyone
/// has seen.
pub fn seen_by_some() -> Color {
    Color { a: 0.4, ..text() }
}

/// How far into a length of time this many seconds is, from 0 to 1.
/// Every motion of the look runs on a share of its own length, so the
/// frame it draws is a function of the clock and never of the frame
/// before it.
pub fn share(since: f64, length: f64) -> f32 {
    (since / length).clamp(0.0, 1.0) as f32
}

/// The smoothstep a motion of the look eases on, so the thing that moves
/// starts and settles rather than beginning and ending on a hard edge.
pub fn eased(share: f32) -> f32 {
    share * share * (3.0 - 2.0 * share)
}

/// The one family the whole display draws in, the italic face of that
/// family, which the second caption line of a two-line card draws in, and the
/// semibold face, which small words on a pale page draw in. All of them come
/// from the brand crate, which carries the files and loads them into the
/// toolkit at startup, so this screen and every other liken display draw the
/// same face.
pub use liken_iced::font::{FAMILY as FONT, ITALIC, SEMIBOLD};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_ground_is_black() {
        assert_eq!(BACKGROUND, Color::from_rgb(0.0, 0.0, 0.0));
    }

    #[test]
    fn the_text_is_the_brand_ink() {
        assert_eq!(text(), palette::dark().ink);
    }

    #[test]
    fn the_secondary_colors_come_from_the_dark_scheme() {
        assert_eq!(muted(), palette::dark().ink_muted);
        assert_eq!(accent(), palette::dark().link);
        assert_eq!(slot(), palette::dark().page);
        assert_eq!(rule(), palette::dark().rule);
    }

    #[test]
    fn the_way_back_takes_as_long_as_the_way_out() {
        const { assert!(RETURN > 0.0) };
        const { assert!(RETURN == DEPARTURE) };
    }

    #[test]
    fn the_lights_stop_short_of_black_and_come_up_faster_than_they_go_down() {
        const { assert!(LIGHTS_FLOOR > 0.0) };
        const { assert!(LIGHTS_FLOOR < 1.0) };
        const { assert!(LIGHTS_UP < LIGHTS_DOWN) };
        const { assert!(LIGHTS_UP < RETURN) };
        const { assert!(LIGHTS_UP < LIGHTS_UP_PALE) };
    }

    #[test]
    fn a_held_key_shortens_a_motion_to_a_share_of_it() {
        const { assert!(HELD_FLOOR > 0.0) };
        const { assert!(HELD_FLOOR < 1.0) };
    }

    #[test]
    fn a_breath_ends_before_the_next_one_starts() {
        const { assert!(BREATH < BREATH_EVERY) };
        const { assert!(BREATH_RELEASE < BREATH) };
    }

    #[test]
    fn a_breath_runs_from_the_marks_color_to_its_peak() {
        let ink = Ink::black();
        assert_eq!(breathed(&ink, 0.0), mark());
        assert_eq!(breathed(&ink, 1.0), breath_peak());
        assert_eq!(breathed(&ink, 2.0), breath_peak());
    }

    #[test]
    fn the_peak_is_opaque_and_brighter_than_the_accent_in_every_channel() {
        let (peak, accent) = (breath_peak(), accent());
        assert_eq!(peak.a, 1.0);
        assert!(peak.r > accent.r && peak.g > accent.g && peak.b > accent.b);
    }

    #[test]
    fn a_motion_runs_from_none_of_its_length_to_all_of_it() {
        assert_eq!(share(-1.0, 2.0), 0.0);
        assert_eq!(share(0.5, 2.0), 0.25);
        assert_eq!(share(3.0, 2.0), 1.0);
    }

    #[test]
    fn the_smoothstep_holds_the_ends_and_the_middle_of_a_motion() {
        assert_eq!(eased(0.0), 0.0);
        assert_eq!(eased(0.5), 0.5);
        assert_eq!(eased(1.0), 1.0);
    }

    // Every role, by its name.
    const ROLES: [(&str, f32); 15] = [
        ("NAME", NAME),
        ("CAPTION", CAPTION),
        ("FACE", FACE),
        ("TITLE", TITLE),
        ("FACTS", FACTS),
        ("TAGLINE", TAGLINE),
        ("PLOT", PLOT),
        ("BUTTON", BUTTON),
        ("STATUS", STATUS),
        ("HEADING", HEADING),
        ("CONTROL", CONTROL),
        ("SCORE", SCORE),
        ("ROW_NAME", ROW_NAME),
        ("DETAIL", DETAIL),
        ("RUN_NAME", RUN_NAME),
    ];

    #[test]
    fn every_role_draws_at_a_step_of_the_scale() {
        for (role, size) in ROLES {
            assert!(
                Step::SCALE.iter().any(|step| step.size() == size),
                "{role} draws at {size}, which is no step"
            );
        }
    }

    #[test]
    fn no_role_draws_under_the_overlays_smallest_type() {
        assert_eq!(Step::Caption.size(), 21.0);
        for (role, size) in ROLES {
            assert!(size >= Step::Caption.size(), "{role} draws at {size}");
        }
    }

    #[test]
    fn the_scale_runs_from_the_largest_step_down_to_the_floor() {
        let sizes = Step::SCALE.map(Step::size);
        assert!(sizes.windows(2).all(|pair| pair[0] > pair[1]), "{sizes:?}");
    }

    #[test]
    fn art_the_person_did_not_choose_draws_under_full_brightness() {
        const { assert!(DIM > 0.0) };
        const { assert!(DIM < 1.0) };
    }
}
