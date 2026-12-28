use super::*;
use crate::look::Typeface;
use crate::views::text::{block_height, height, measured, sentences, tallest, wrapped};

const FACE: Typeface = Typeface::regular(25.0);

// Each width that this text is set in gives the same result on a machine with
// a Japanese font and on one without. A character is 25 pixels wide in the
// first case, and in the second it is an empty box of 15.
const PLOT: &str = "年老いた両親が東京の子供たちを訪ねる。子供たちは忙しく、二人の相手を\
                    する時間がない。やがて二人は静かに故郷へ帰る。";

#[test]
fn a_japanese_plot_breaks_into_lines_inside_the_width() {
    let lines = wrapped(PLOT, FACE, 250.0);
    assert!(lines.len() > 2, "{lines:?}");
    assert_eq!(lines.concat(), PLOT);
    for line in &lines {
        assert!(measured(line, FACE) <= 250.0, "{line}");
        assert!(!line.starts_with(['。', '、']), "{line}");
    }
}

#[test]
fn a_cut_japanese_plot_ends_on_a_sentence() {
    assert_eq!(
        sentences(PLOT, FACE, 520.0, 1),
        "年老いた両親が東京の子供たちを訪ねる。"
    );
    assert_eq!(sentences(PLOT, FACE, 9_000.0, 1), PLOT);
}

#[test]
fn a_first_japanese_sentence_the_lines_cannot_hold_ends_in_an_ellipsis() {
    let shown = sentences(PLOT, FACE, 120.0, 2);
    assert!(shown.ends_with('…'), "{shown}");
    assert!(PLOT.starts_with(shown.trim_end_matches('…')), "{shown}");
    assert_eq!(wrapped(&shown, FACE, 120.0).len(), 2);
}

#[test]
fn a_mark_that_ends_a_sentence_needs_no_space_after_it() {
    let cases = [
        ("終わり。続き", Some("終わり。")),
        ("「終わり。」続き", Some("「終わり。」")),
        ("एक था राजा। एक", Some("एक था राजा।")),
        ("続き、まだ", None),
        ("A plot. More", None),
    ];
    for (content, ends) in cases {
        assert_eq!(stop(content).map(|end| &content[..end]), ends);
    }
}

#[test]
fn only_a_script_with_taller_letters_has_taller_lines() {
    for content in ["Nosferatu", "東京物語", "기생충", "रामायण", "Носферату"]
    {
        assert_eq!(leading(content), LEADING, "{content}");
        assert_eq!(cap(content, 4), 4, "{content}");
    }
    for content in ["བོད་སྐད", "لا إله", "မြန်မာ", "ภาษาไทย"]
    {
        assert!(leading(content) > LEADING, "{content}");
    }
}

// A page gives a plot the room of a number of lines, and what is under the
// plot starts where that room ends.
#[test]
fn a_block_of_a_tall_script_stands_in_the_room_of_its_lines() {
    let plot = "བོད་སྐད་ ".repeat(80);
    for lines in 1..=5 {
        let taken = block_height(&plot, FACE, 700.0, lines);
        assert!(taken > 0.0);
        assert!(
            taken <= tallest(lines, FACE.size),
            "{lines} lines take {taken}"
        );
    }
}

#[test]
fn the_tallest_block_is_never_shorter_than_its_lines_of_english() {
    for lines in 0..=6 {
        let least = height(lines, 1.0);
        let most = tallest(lines, 1.0);
        assert!(
            (least..least + 2.0 / 3.0 * LEADING).contains(&most),
            "{lines}: {most}"
        );
    }
}

#[test]
fn a_tibetan_line_stands_lower_than_the_shaper_puts_it() {
    assert!(sink("བོད་སྐད") > 0.0);
    for content in ["The General", "東京物語", "เรื่องเล่า"] {
        assert_eq!(sink(content), 0.0, "{content}");
    }
}

#[test]
fn a_letter_of_a_right_to_left_script_is_found_anywhere_in_a_line() {
    let cases = [
        ("Title \u{5e2}\u{5d1}", true),
        ("\u{627}\u{644}", true),
        ("東京物語", false),
        ("The General", false),
    ];
    for (content, found) in cases {
        assert_eq!(right_to_left(content), found, "{content}");
    }
}
