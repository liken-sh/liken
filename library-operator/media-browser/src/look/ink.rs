// The colors of text, lines, and focus on one page. A page is light or dark
// by its art, so a view takes its colors from the page it draws on.

use iced_winit::core::Color;

use super::{
    BREATH_LIFT, Pen, accent, breath_peak, faint, mark, mixed, muted, rule, slot, text, track,
};
use crate::art::PageColor;

/// The colors a view draws with. The colors of a composed page are opaque,
/// because a translucent dark color loses its contrast on a light page. The
/// ones that text is written in are pens, which carry their weight too.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Ink {
    pub text: Pen,
    pub muted: Pen,
    pub faint: Pen,
    pub accent: Color,
    pub mark: Color,
    pub breath: Color,
    pub rule: Color,
    pub track: Color,
    /// The track of a playback bar while a mark under it holds focus.
    pub held: Color,
    /// The fill of a slot whose art has not landed or will not come.
    pub slot: Color,
    /// The name in that slot.
    pub named: Pen,
}

impl Ink {
    /// The colors on black: the walls, the home page, and every dark plate.
    pub fn black() -> Self {
        Self {
            text: Pen::regular(text()),
            muted: Pen::regular(muted()),
            faint: Pen::regular(faint()),
            accent: accent(),
            mark: mark(),
            breath: breath_peak(),
            rule: rule(),
            track: track(),
            held: muted(),
            slot: slot(),
            named: Pen::regular(muted()),
        }
    }

    /// The colors on the page of a title. A dark page has the colors of a card
    /// in its color. On a light page the renderer blends the edge of a letter in
    /// linear light, which thins a dark stroke, so the ink of the words alone
    /// says too little about how well they read. The words there are darker than
    /// a card's and semibold.
    pub fn on(page: &PageColor) -> Self {
        let card = Self::card(page);
        if !page.pale {
            return card;
        }
        let text = Pen::semibold(page.shade(0.15, TINT));
        let muted = Pen::semibold(page.shade(0.22, TINT));
        Self {
            text,
            muted,
            faint: muted,
            named: text,
            ..card
        }
    }

    /// The colors on a composed card, which is the home page's banner. A light
    /// card takes dark text in its own hue, and a dark card takes light text. A
    /// bar's track and a rule are mixed with the page here and not by the
    /// renderer, so both are opaque.
    pub fn card(page: &PageColor) -> Self {
        let (text, muted, accent) = match page.pale {
            true => (page.shade(0.22, TINT), page.shade(0.33, TINT), OLIVE),
            false => (LIGHT, LIGHT_MUTED, accent()),
        };
        let ground = mixed(page.top, page.foot, 0.5);
        Self {
            text: Pen::regular(text),
            muted: Pen::regular(muted),
            faint: Pen::regular(muted),
            accent,
            mark: accent,
            breath: mixed(accent, text, BREATH_LIFT),
            rule: mixed(ground, muted, 0.20),
            track: mixed(ground, muted, 0.38),
            held: muted,
            // A dark slot on a light page is a hole, and a row of them flashes
            // as its faces land, so a light page's slot is a tint of the page. The
            // rows of slots stand at the foot of the page.
            slot: match page.pale {
                true => mixed(page.foot, text, 0.13),
                false => slot(),
            },
            named: Pen::regular(match page.pale {
                true => text,
                false => super::muted(),
            }),
        }
    }
}

impl Ink {
    /// The colors of the browser's strip over the art of this page, whose
    /// words are dark or light by the art and not by the page. Its parts are
    /// thin or small, so all of them take the strongest color. They are regular
    /// over light art too, so the clock is one width on every page.
    pub fn over(page: &PageColor, dark: bool) -> Self {
        let ink = Self::card(&PageColor {
            pale: dark,
            ..*page
        });
        let words = ink.text.color;
        let strong = |color: Color| mixed(color, words, 0.7);
        // What a letter is cut out of its disc in.
        let rule = match dark {
            true => LIGHT,
            false => page.shade(0.22, TINT),
        };
        Self {
            muted: ink.text,
            faint: ink.text,
            // The focus outline keeps some of its green. The art is quiet
            // enough for the text and no more, so it takes most of the text's
            // strength.
            accent: strong(ink.accent),
            mark: strong(ink.mark),
            breath: words,
            rule,
            track: mixed(rule, words, 0.38),
            ..ink
        }
    }

    /// The colors this far, from 0 to 1, of the way to another page's. The
    /// words keep their own weight all the way, because a face has no step
    /// between two weights, and words that changed it would jump.
    pub fn toward(&self, to: &Self, share: f32) -> Self {
        // The mix of two equal colors can differ from them in the last bit.
        let mix = |from: Color, to: Color| match share >= 1.0 {
            true => to,
            false => mixed(from, to, share),
        };
        let pen = |from: Pen, to: Pen| Pen {
            color: mix(from.color, to.color),
            ..from
        };
        Self {
            text: pen(self.text, to.text),
            muted: pen(self.muted, to.muted),
            faint: pen(self.faint, to.faint),
            accent: mix(self.accent, to.accent),
            mark: mix(self.mark, to.mark),
            breath: mix(self.breath, to.breath),
            rule: mix(self.rule, to.rule),
            track: mix(self.track, to.track),
            held: mix(self.held, to.held),
            slot: mix(self.slot, to.slot),
            named: pen(self.named, to.named),
        }
    }
}

// The most chroma dark text takes from its page. More than this reads as
// colored text.
const TINT: f32 = 0.035;

// The focus color on a light page, the darkest green of the palette. The
// pale green of a dark page is all but invisible there.
const OLIVE: Color = Color::from_rgb8(0x4a, 0x5d, 0x3a);

const LIGHT: Color = Color::from_rgb8(0xe8, 0xe8, 0xe8);
const LIGHT_MUTED: Color = Color::from_rgb8(0xc9, 0xcd, 0xd2);

#[cfg(test)]
mod tests {
    use iced_winit::core::font::Weight;

    use super::*;

    // A page about as light as the ones the art of a film gives, in a warm hue.
    fn page(pale: bool) -> PageColor {
        let color = match pale {
            true => Color::from_rgb8(201, 190, 162),
            false => Color::from_rgb8(30, 27, 20),
        };
        PageColor {
            pale,
            top: color,
            foot: color,
            hue: 1.6,
            chroma: 0.04,
        }
    }

    #[test]
    fn small_words_are_semibold_on_the_pale_page_of_a_title_and_nowhere_else() {
        let cases = [
            ("a pale title", Ink::on(&page(true)), Weight::Semibold),
            ("a dark title", Ink::on(&page(false)), Weight::Normal),
            ("a pale banner", Ink::card(&page(true)), Weight::Normal),
            ("a dark banner", Ink::card(&page(false)), Weight::Normal),
            ("black", Ink::black(), Weight::Normal),
            ("light art", Ink::over(&page(true), true), Weight::Normal),
            ("dark art", Ink::over(&page(true), false), Weight::Normal),
        ];
        for (name, ink, weight) in cases {
            for pen in [ink.text, ink.muted, ink.faint, ink.named] {
                assert_eq!(pen.weight, weight, "{name}");
            }
        }
    }

    // The words that a card calls its text are the quiet words of a page.
    #[test]
    fn the_words_of_a_pale_page_are_darker_than_a_card_s_and_the_lines_are_the_same() {
        let (title, card) = (Ink::on(&page(true)), Ink::card(&page(true)));
        assert_eq!(title.muted.color, card.text.color);
        assert_eq!(title.faint.color, card.text.color);
        assert!(title.text.color.relative_luminance() < 0.004);
        assert!(card.text.color.relative_luminance() > 0.01);
        let lines = |ink: Ink| {
            [
                ink.accent, ink.breath, ink.rule, ink.track, ink.held, ink.slot,
            ]
        };
        assert_eq!(lines(title), lines(card));
    }

    #[test]
    fn a_dark_page_has_the_inks_of_a_card() {
        assert_eq!(Ink::on(&page(false)), Ink::card(&page(false)));
    }

    // The clock and the glass go from the art to the page as it scrolls. Their
    // words end in the page's color and never change their weight or width.
    #[test]
    fn words_that_go_to_another_page_s_ink_take_its_color_and_keep_their_weight() {
        let (strip, title) = (Ink::over(&page(true), true), Ink::on(&page(true)));
        for share in [0.0, 0.5, 1.0] {
            let weight = strip.toward(&title, share).text.weight;
            assert_eq!(weight, Weight::Normal, "{share}");
        }
        assert_eq!(strip.toward(&title, 1.0).text.color, title.text.color);
        assert_eq!(strip.toward(&title, 1.0).rule, title.rule);
    }
}
