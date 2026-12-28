// The text primitive: one line, or a block cut to a number of lines. Both
// answer the height they took, so a page stacks its blocks.

use std::f32::consts::FRAC_PI_2;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::font::Weight;
use iced_winit::core::text::{Alignment, LineHeight, Shaping};
use iced_winit::core::{Color, Font, Pixels, Point, Rectangle, Vector};

use super::{area, label, set};
use crate::look::{Pen, Typeface};

// The cut of a block to its cap of lines, with the ellipsis or the
// sentence's end that the last line ends on.
mod clamp;
// The bounded caches for the widths and cuts a frame asks for again.
mod memo;

use self::memo::Memo;

/// The height of one line as a share of its size. Every block of text on
/// a page is measured in it.
pub const LEADING: f32 = 1.32;

// The width of an average glyph as a share of its size. It decides
// whether a block is longer than its cap.
const ADVANCE: f32 = 0.5;

// How much wider the semibold face sets the same words than the regular one.
const SEMIBOLD: f32 = 1.03;

/// How many characters of this face a width holds. It is an estimate from
/// the average advance, because the shaper runs on the draw path and a
/// caller decides its geometry before it draws.
pub fn fits(face: Typeface, width: f32) -> usize {
    (width / advance(face)).max(0.0) as usize
}

/// The width this content takes in this face, from the same average advance
/// the line count uses.
pub fn width(content: &str, face: Typeface) -> f32 {
    content.chars().count() as f32 * advance(face)
}

// The width of an average glyph of this face, in logical pixels.
fn advance(face: Typeface) -> f32 {
    let share = match face.measure().font.weight {
        Weight::Semibold => ADVANCE * SEMIBOLD,
        _ => ADVANCE,
    };
    face.size * share
}

// How many values each cache keeps. A screen draws a few dozen strings,
// and a page that opens shapes its own, so these cover the frames a
// screen draws and the screens around it.
const MEASURED_WIDTHS_KEPT: usize = 512;
const MEASURED_CUTS_KEPT: usize = 128;
const SENTENCES_KEPT: usize = 32;

// The bits of a size and the font at it, which a face is kept by.
type Sized = (u32, Font);

thread_local! {
    static MEASURED_WIDTHS: Memo<(String, Sized), f32> = Memo::new(MEASURED_WIDTHS_KEPT);
    static MEASURED_CUTS: Memo<(String, Sized, u32), String> = Memo::new(MEASURED_CUTS_KEPT);
    static SENTENCES: Memo<(String, Sized, u32, usize), String> = Memo::new(SENTENCES_KEPT);
}

/// The width this content draws at, from the shaper's own paragraph over
/// the display's font, so a line placed after it never drifts with the
/// glyphs the estimate cannot see. The measure shapes with the brand's
/// faces, loaded once on the first call, so a test and the screen measure
/// the same face. A frame measures the same lines again, so the width is
/// kept and a miss shapes it.
pub fn measured(content: &str, face: Typeface) -> f32 {
    let key = (content.to_string(), face.key());
    MEASURED_WIDTHS.with(|widths| widths.get(key, || shaped_width(content, face)))
}

fn shaped_width(content: &str, face: Typeface) -> f32 {
    use iced_winit::core::text::{Paragraph, Text, Wrapping};
    static FACES: std::sync::Once = std::sync::Once::new();
    FACES.call_once(liken_iced::font::load);
    let paragraph = iced_wgpu::graphics::text::Paragraph::with_text(Text {
        content,
        bounds: iced_winit::core::Size::INFINITE,
        size: Pixels(face.size),
        line_height: LineHeight::Absolute(Pixels(face.size * LEADING)),
        font: face.font,
        align_x: Alignment::Left,
        align_y: Vertical::Top,
        shaping: Shaping::Advanced,
        wrapping: Wrapping::None,
    });
    paragraph.min_width()
}

/// The content cut to what one line of this width holds in this face,
/// with an ellipsis where it was cut. A caption band is one line tall,
/// and a line the shaper wrapped would show the tops of its second line
/// inside the band's clip.
pub fn cut(content: &str, face: Typeface, width: f32) -> String {
    let room = fits(face, width);
    if content.chars().count() <= room {
        return content.to_string();
    }
    let kept: String = content.chars().take(room.saturating_sub(1)).collect();
    format!("{}\u{2026}", kept.trim_end())
}

/// The content cut to the widest prefix the shaper sets inside this
/// width, with the same ellipsis `cut` leaves. The estimate under `cut`
/// can call a caption short enough that the shaper sets wider than its
/// band, so a caption that has to fit exactly is cut here. The cut is
/// kept because a page measures the same facts line on every frame.
pub fn measured_cut(content: &str, face: Typeface, width: f32) -> String {
    let key = (content.to_string(), face.key(), width.to_bits());
    MEASURED_CUTS.with(|cuts| cuts.get(key, || cut_to_width(content, face, width)))
}

fn cut_to_width(content: &str, face: Typeface, width: f32) -> String {
    if measured(content, face) <= width {
        return content.to_string();
    }
    let letters: Vec<char> = content.chars().collect();
    let (mut kept, mut over) = (0, letters.len());
    while kept < over {
        let middle = (kept + over).div_ceil(2);
        match measured(&ellipsed(&letters[..middle]), face) <= width {
            true => kept = middle,
            false => over = middle - 1,
        }
    }
    ellipsed(&letters[..kept])
}

// One ellipsis after the letters that were kept, the convention `cut`
// writes.
fn ellipsed(letters: &[char]) -> String {
    let kept: String = letters.iter().collect();
    format!("{}\u{2026}", kept.trim_end())
}

/// The content broken into the lines this width holds in this face, on the
/// spaces between its words, from the shaper's own measure. A word wider than
/// the line takes a line of its own and runs past the width. A caller that
/// stacks the lines itself wraps here, because the shaper's own wrap draws
/// the lines but answers no count of them, and the caller needs the count to
/// place what follows.
pub fn wrapped(content: &str, face: Typeface, width: f32) -> Vec<String> {
    let mut lines: Vec<String> = Vec::new();
    for word in content.split_whitespace() {
        match lines.last_mut() {
            Some(line) if measured(&format!("{line} {word}"), face) <= width => {
                line.push(' ');
                line.push_str(word);
            }
            _ => lines.push(word.to_string()),
        }
    }
    lines
}

/// The content cut to the whole sentences that `cap` lines of this width
/// hold in this face, so a cut plot ends on its own full stop and not in
/// the middle of a thought. Content the lines hold whole comes back whole.
/// Where the lines cannot hold even the first sentence, they hold as many
/// words as they can and the last line ends on an ellipsis.
///
/// The lines wrap the way [`wrapped`] wraps, one word at a time, so the
/// lines of the answer are the first lines of the whole content and the
/// walk stops at the first word past the cap. The answer is kept because
/// the banner draws the same plot on every frame.
pub fn sentences(content: &str, face: Typeface, width: f32, cap: usize) -> String {
    let key = (content.to_string(), face.key(), width.to_bits(), cap);
    SENTENCES.with(|sentences| sentences.get(key, || sentences_of(content, face, width, cap)))
}

fn sentences_of(content: &str, face: Typeface, width: f32, cap: usize) -> String {
    let words: Vec<&str> = content.split_whitespace().collect();
    let mut lines: Vec<String> = Vec::new();
    let mut whole = 0;
    for (index, word) in words.iter().enumerate() {
        let joins = lines
            .last()
            .is_some_and(|line| measured(&format!("{line} {word}"), face) <= width);
        if joins {
            if let Some(line) = lines.last_mut() {
                line.push(' ');
                line.push_str(word);
            }
        } else if lines.len() == cap {
            return cut_at(&words, whole, lines, face, width);
        } else {
            lines.push(word.to_string());
        }
        if ends_sentence(word, words.get(index + 1).copied()) {
            whole = index + 1;
        }
    }
    words.join(" ")
}

// The words through the last whole sentence, or the lines with an
// ellipsis where no sentence ended inside them.
fn cut_at(
    words: &[&str],
    whole: usize,
    mut lines: Vec<String>,
    face: Typeface,
    width: f32,
) -> String {
    if whole > 0 {
        return words[..whole].join(" ");
    }
    if let Some(last) = lines.last_mut() {
        while measured(&format!("{last}\u{2026}"), face) > width {
            match last.rfind(' ') {
                Some(space) => last.truncate(space),
                None => break,
            }
        }
        last.push('\u{2026}');
    }
    lines.join(" ")
}

// The titles and the honorifics a plot writes with a full stop inside a
// sentence.
const ABBREVIATIONS: [&str; 12] = [
    "Mr.", "Mrs.", "Ms.", "Dr.", "St.", "Jr.", "Sr.", "Lt.", "Col.", "Gen.", "Capt.", "vs.",
];

// Whether a sentence ends after this word: the word ends in a full stop,
// a question mark, or an exclamation mark, past any closing quote or
// bracket, and the next word starts a sentence. A title such as "Mr." and
// an initial such as "J." end none.
fn ends_sentence(word: &str, next: Option<&str>) -> bool {
    let bare = word.trim_end_matches(['"', '\'', ')', '\u{201d}', '\u{2019}']);
    if !bare.ends_with(['.', '!', '?']) || ABBREVIATIONS.contains(&bare) {
        return false;
    }
    let initial = bare.chars().count() == 2 && bare.starts_with(char::is_uppercase);
    let starts = next.is_none_or(|next| {
        next.trim_start_matches(['"', '\'', '(', '\u{201c}', '\u{2018}'])
            .starts_with(|first: char| first.is_uppercase() || first.is_ascii_digit())
    });
    !initial && starts
}

/// How many lines this content takes in this face at this width. The count
/// is an estimate from the number of characters, because the shaper runs
/// on the draw path and the page decides its geometry before it draws.
pub fn lines(content: &str, face: Typeface, width: f32) -> usize {
    if content.is_empty() {
        return 0;
    }
    content.chars().count().div_ceil(fits(face, width).max(1))
}

/// The height a number of lines takes at this size.
pub fn height(lines: usize, size: f32) -> f32 {
    lines as f32 * size * LEADING
}

/// One line of text with its left edge at `at`, wrapped where the
/// content is longer than the width. The answer is the height it took,
/// and zero for a line the item does not carry, so the caller stacks the
/// next line under it.
pub fn line(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Point,
    size: f32,
    pen: Pen,
    width: f32,
) -> f32 {
    line_in(frame, content, at, pen.face(size), pen.color, width)
}

/// One line in a named face, so a tagline draws in the family's italic
/// while every other line keeps the upright face of its pen.
pub fn line_in(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Point,
    face: Typeface,
    color: Color,
    width: f32,
) -> f32 {
    if content.is_empty() {
        return 0.0;
    }
    let text = set(
        content,
        at,
        face,
        color,
        Alignment::Left,
        Vertical::Top,
        width,
    );
    crate::views::ink::ink(frame, text);
    height(lines(content, face, width), face.size)
}

/// One line centered in its band and clipped to it, so a long line never
/// runs off the screen or over what is beside it. The line is cut to the
/// band's width with an ellipsis, because a band is one line tall and a
/// wrapped line would show the tops of a second. A band with nothing in
/// it draws nothing.
pub fn centered(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    band: Rectangle,
    size: f32,
    pen: Pen,
) {
    let cut = cut(content, pen.face(size), band.width);
    shown(frame, &cut, band, size, pen);
}

/// One line centered in its band and clipped to it, drawn as it stands.
/// The caller cut it to the band at the read, and a second cut by the
/// estimate would take letters the shaper set inside the band.
pub fn shown(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    band: Rectangle,
    size: f32,
    pen: Pen,
) {
    faced(frame, content, band, pen.face(size), pen.color);
}

/// One line centered in its band and clipped to it, in a named face, so
/// a caption's second line draws in the family's italic while every
/// other line keeps the upright face of its pen.
pub fn faced(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    band: Rectangle,
    face: Typeface,
    color: Color,
) {
    if content.is_empty() {
        return;
    }
    crate::views::clip::within(frame, band, |frame| {
        crate::views::ink::ink(
            frame,
            set(
                content,
                Point::new(band.center_x(), band.y),
                face,
                color,
                Alignment::Center,
                Vertical::Top,
                f32::INFINITY,
            ),
        );
    });
}

/// One line turned a quarter circle inside its box, so it reads from the
/// foot of the box to its head. A jump rail's bars and a metro strip's
/// lines are both tall and narrow, and words along them are read this
/// way. The turn puts the words on the path renderer, which draws them
/// as a mesh and not as a line of text, so they go into the same buffer
/// as the shapes under them and draw over what the caller drew first. A
/// clip of their own would take them out of that buffer and the shapes
/// would then cover them, so the caller cuts the words to the box
/// instead.
pub fn upward(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Rectangle,
    size: f32,
    pen: Pen,
) {
    turned(frame, content, at, size, pen, -FRAC_PI_2);
}

/// The same quarter turn the other way, so the line reads from the head
/// of the box to its foot, the way a title reads down the spine of a
/// book. `upward` above says why the caller cuts the words to the box.
pub fn downward(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Rectangle,
    size: f32,
    pen: Pen,
) {
    turned(frame, content, at, size, pen, FRAC_PI_2);
}

// One line turned this far about the middle of its box.
fn turned(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Rectangle,
    size: f32,
    pen: Pen,
    angle: f32,
) {
    frame.with_save(|frame| {
        frame.translate(Vector::new(at.center_x(), at.center_y()));
        frame.rotate(angle);
        crate::views::ink::ink(
            frame,
            label(
                content,
                Point::ORIGIN,
                size,
                pen,
                Alignment::Center,
                Vertical::Center,
                // The words are cut to the box already, and a width the
                // shaper may exceed would wrap them into a second line that
                // draws across the first once the box turns them.
                f32::INFINITY,
            ),
        );
    });
}

/// A block of text cut to `cap` lines, with the last line ended the way
/// `clamp::clamped` ends it where the text goes on. The answer is the height
/// the block took, so the caller stacks the next block under it.
pub fn block(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Point,
    size: f32,
    pen: Pen,
    width: f32,
    cap: usize,
) -> f32 {
    block_in(frame, content, at, pen.face(size), pen.color, width, cap)
}

/// The height a block of this content takes once [`block`] cuts it to
/// `cap` lines. A page that places another block under this one asks
/// here, so the space the page leaves and the lines the block draws are
/// one count.
pub fn block_height(content: &str, face: Typeface, width: f32, cap: usize) -> f32 {
    height(
        clamp::kept(content, face.measure(), width, cap).1,
        face.size,
    )
}

/// A block in a named face, so a tagline draws in the family's italic
/// while every other block keeps the upright face of its pen.
pub fn block_in(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    at: Point,
    face: Typeface,
    color: Color,
    width: f32,
    cap: usize,
) -> f32 {
    let (kept, taken) = clamp::kept(content, face.measure(), width, cap);
    if taken == 0 {
        return 0.0;
    }
    let height = height(taken, face.size);
    let block = area(at.x, at.y, width, height);

    // The lines are broken already, so the shaper draws them as they
    // stand and wraps none of them again. The clip keeps a word wider
    // than the column inside the space the page gave the block.
    crate::views::clip::within(frame, block, |frame| {
        let text = set(
            &kept,
            at,
            face,
            color,
            Alignment::Left,
            Vertical::Top,
            f32::INFINITY,
        );
        crate::views::ink::ink(frame, text);
    });

    height
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::look;

    // The face and the width the sentence cases are set at: about forty
    // characters a line.
    const FACE: Typeface = Typeface::regular(25.0);
    const WIDTH: f32 = 500.0;

    #[test]
    fn a_plot_the_lines_hold_whole_stays_whole() {
        let plot = "A spy goes to Harlem. He meets a voodoo priest.";
        assert_eq!(sentences(plot, FACE, WIDTH, 2), plot);
    }

    #[test]
    fn a_long_plot_keeps_the_whole_sentences_the_lines_hold() {
        let plot = "A spy goes to Harlem. He meets a voodoo priest who reads \
                    the cards. Then he follows a heroin trail to the bayou and \
                    a gangster boss who runs it from a restaurant.";
        let shown = sentences(plot, FACE, WIDTH, 2);
        assert_eq!(
            shown,
            "A spy goes to Harlem. He meets a voodoo priest who reads the cards."
        );
        assert!(wrapped(&shown, FACE, WIDTH).len() <= 2);
    }

    #[test]
    fn a_title_or_an_initial_with_a_full_stop_ends_no_sentence() {
        let plot = "Bond meets Mr. Big and J. W. Pepper on the bayou. \
                    Then a long chase across the river ends at a farm full of \
                    crocodiles and a boat yard.";
        assert_eq!(
            sentences(plot, FACE, WIDTH, 2),
            "Bond meets Mr. Big and J. W. Pepper on the bayou."
        );
    }

    #[test]
    fn a_first_sentence_the_lines_cannot_hold_ends_in_an_ellipsis() {
        let plot = "word ".repeat(60) + "end.";
        let shown = sentences(&plot, FACE, WIDTH, 2);
        assert!(shown.ends_with('\u{2026}'), "{shown}");
        assert_eq!(wrapped(&shown, FACE, WIDTH).len(), 2);
    }

    #[test]
    fn a_caption_longer_than_its_band_ends_in_an_ellipsis() {
        let room = fits(Typeface::regular(16.0), 120.0);
        let long: String = "a".repeat(room + 5);
        let shown = cut(&long, Typeface::regular(16.0), 120.0);
        assert_eq!(shown.chars().count(), room);
        assert!(shown.ends_with('\u{2026}'));
        assert_eq!(cut("short", Typeface::regular(16.0), 120.0), "short");
    }

    #[test]
    fn a_caption_the_shaper_sets_wider_than_its_band_is_cut_to_fit_it() {
        let long = "W".repeat(40);
        let shown = measured_cut(&long, Typeface::regular(18.0), 200.0);
        assert!(shown.ends_with('\u{2026}'));
        assert!(shown.chars().count() < long.chars().count());
        assert!(measured(&shown, Typeface::regular(18.0)) <= 200.0);
    }

    #[test]
    fn a_caption_the_shaper_sets_inside_its_band_is_cut_nowhere() {
        assert_eq!(
            measured_cut("Specimen 0001", Typeface::regular(18.0), 2_000.0),
            "Specimen 0001"
        );
        assert_eq!(measured_cut("", Typeface::regular(18.0), 200.0), "");
    }

    #[test]
    fn a_band_too_narrow_for_one_letter_holds_the_ellipsis_alone() {
        assert_eq!(
            measured_cut("Specimen 0001", Typeface::regular(18.0), 0.0),
            "\u{2026}"
        );
    }

    #[test]
    fn a_wrap_breaks_the_words_into_the_lines_the_width_holds() {
        let lines = wrapped("Years from the Long Survey", Typeface::regular(18.0), 80.0);
        assert!(lines.len() > 1, "{lines:?}");
        assert_eq!(lines.concat().replace(' ', ""), "YearsfromtheLongSurvey");
        for line in &lines {
            assert!(
                measured(line, Typeface::regular(18.0)) <= 80.0 || !line.contains(' '),
                "{line}"
            );
        }
        assert_eq!(
            wrapped("Years from the Long Survey", Typeface::regular(18.0), 400.0).len(),
            1
        );
    }

    #[test]
    fn a_word_wider_than_the_line_takes_a_line_of_its_own() {
        let lines = wrapped("Days from the Anthropocene", Typeface::regular(18.0), 10.0);
        assert_eq!(lines, ["Days", "from", "the", "Anthropocene"]);
        assert!(wrapped("", Typeface::regular(18.0), 100.0).is_empty());
    }

    #[test]
    fn a_short_block_is_one_line() {
        assert_eq!(lines("A short plot.", Typeface::regular(28.0), 900.0), 1);
    }

    #[test]
    fn a_line_the_item_does_not_carry_takes_no_height() {
        assert_eq!(lines("", Typeface::regular(28.0), 900.0), 0);
        assert_eq!(height(0, 28.0), 0.0);
    }

    #[test]
    fn a_long_block_runs_past_four_lines() {
        let plot = "word ".repeat(80);
        assert!(lines(&plot, Typeface::regular(28.0), 900.0) > 4);
    }

    #[test]
    fn a_narrow_block_holds_fewer_characters() {
        let plot = "word ".repeat(20);
        assert!(
            lines(&plot, Typeface::regular(28.0), 120.0)
                > lines(&plot, Typeface::regular(28.0), 1800.0)
        );
    }

    #[test]
    fn a_band_holds_the_characters_its_width_allows() {
        assert_eq!(fits(Typeface::regular(26.0), 320.0), 24);
        assert_eq!(fits(Typeface::regular(26.0), 640.0), 49);
        assert_eq!(fits(Typeface::regular(26.0), 0.0), 0);
    }

    #[test]
    fn a_width_and_a_count_of_characters_agree() {
        assert_eq!(width("abcd", Typeface::regular(26.0)), 4.0 * 26.0 * ADVANCE);
        assert_eq!(width("", Typeface::regular(26.0)), 0.0);
        assert_eq!(
            fits(
                Typeface::regular(26.0),
                width("abcd", Typeface::regular(26.0))
            ),
            4
        );
    }

    #[test]
    fn a_line_is_as_tall_as_its_size_and_its_leading() {
        assert_eq!(height(2, 30.0), 2.0 * 30.0 * LEADING);
    }

    const SEMIBOLD_FACE: Typeface = Typeface::upright(25.0, Weight::Semibold);

    // The two faces share every cache, and a page of each kind can draw the
    // same words, so each width comes back for its own face in any order.
    #[test]
    fn the_same_words_have_a_width_of_their_own_in_each_face() {
        let words = "Two faces of one line";
        let regular = measured(words, FACE);
        let semibold = measured(words, SEMIBOLD_FACE);
        assert!(semibold > regular * 1.02, "{semibold} over {regular}");
        assert_eq!(measured(words, FACE), regular);
        assert!(width(words, SEMIBOLD_FACE) > width(words, FACE));
    }

    #[test]
    fn a_semibold_line_is_cut_and_wrapped_to_its_own_width() {
        let room = measured(FACTS, FACE);
        assert_eq!(measured_cut(FACTS, FACE, room), FACTS);
        let shown = measured_cut(FACTS, SEMIBOLD_FACE, room);
        assert!(shown.ends_with('\u{2026}'), "{shown}");
        assert!(measured(&shown, SEMIBOLD_FACE) <= room);

        for line in clamp::clamped(PLOT, SEMIBOLD_FACE, WIDTH, 4) {
            assert!(measured(&line, SEMIBOLD_FACE) <= WIDTH, "{line}");
        }
    }

    // The words fit two lines of the regular face to the last pixel, so the
    // semibold ones need a third.
    #[test]
    fn a_block_is_as_tall_as_the_lines_of_the_face_it_draws_in() {
        let line = "a plot that fills its line";
        let block = [line; 2].join(" ");
        let room = measured(line, FACE);
        assert_eq!(block_height(&block, FACE, room, 4), height(2, FACE.size));
        assert_eq!(
            block_height(&block, SEMIBOLD_FACE, room, 4),
            height(3, FACE.size)
        );
    }

    // One facts line and one plot, the two strings a title's page measures
    // on every frame. The test repeats the frame's measurements a hundred
    // times, so the shaper's cost stands well above the noise of a test
    // machine and a cache that answers them runs well under the ceiling.
    const FACTS: &str = "Science Fiction, Thriller, Adventure · 2027 · 1h 42m · PG-13";
    const PLOT: &str = "A young woman insists that her father is trapped somewhere below the \
                        old house on the hill and that the doctor who runs the hospital knows \
                        more than he says about the box her father bought from a stranger in \
                        a market. She goes after him with only a map and a lantern. Then the \
                        story turns.";

    #[test]
    fn a_frame_that_measures_the_same_text_again_answers_from_the_cache() {
        // Load the faces and shape the strings once before the clock starts.
        let _ = measured(FACTS, Typeface::regular(look::FACTS));
        let _ = sentences(PLOT, Typeface::regular(look::TAGLINE), 700.0, 2);

        let started = std::time::Instant::now();
        let (mut widths, mut cut, mut shown) = (0.0_f32, 0_usize, 0_usize);
        for _ in 0..100 {
            widths += measured(FACTS, Typeface::regular(look::FACTS));
            cut += measured_cut(FACTS, Typeface::regular(look::FACTS), 420.0).len();
            shown += sentences(PLOT, Typeface::regular(look::TAGLINE), 700.0, 2).len();
        }
        let elapsed = started.elapsed();

        assert!(widths > 0.0 && cut > 0 && shown > 0);
        assert!(
            elapsed < std::time::Duration::from_millis(250),
            "100 frames measured in {elapsed:?}"
        );
    }
}
