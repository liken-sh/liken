// The colors of text, lines, and focus on one page. A page is light or dark
// by its art, so a view takes its colors from the page it draws on.

use iced_winit::core::Color;

use super::{BREATH_LIFT, accent, breath_peak, faint, mark, mixed, muted, rule, slot, text, track};
use crate::art::PageColor;

/// The colors a view draws with. The colors of a composed page are opaque,
/// because a translucent dark color loses its contrast on a light page.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Ink {
    pub text: Color,
    pub muted: Color,
    pub faint: Color,
    pub accent: Color,
    pub mark: Color,
    pub breath: Color,
    pub rule: Color,
    pub track: Color,
    /// The fill of a slot whose art has not landed or will not come.
    pub slot: Color,
    /// The name in that slot.
    pub named: Color,
}

impl Ink {
    /// The colors on black: the walls, the home page, and every dark plate.
    pub fn black() -> Self {
        Self {
            text: text(),
            muted: muted(),
            faint: faint(),
            accent: accent(),
            mark: mark(),
            breath: breath_peak(),
            rule: rule(),
            track: track(),
            slot: slot(),
            named: muted(),
        }
    }

    /// The colors on a composed page. A light page takes dark text in its
    /// own hue, and a dark page takes light text. A bar's track and a rule
    /// are mixed with the page here and not by the renderer, so both are
    /// opaque.
    pub fn on(page: &PageColor) -> Self {
        let (text, muted, accent) = match page.pale {
            true => (page.shade(0.22, TINT), page.shade(0.33, TINT), OLIVE),
            false => (LIGHT, LIGHT_MUTED, accent()),
        };
        let ground = mixed(page.top, page.foot, 0.5);
        Self {
            text,
            muted,
            faint: muted,
            accent,
            mark: accent,
            breath: mixed(accent, text, BREATH_LIFT),
            rule: mixed(ground, muted, 0.20),
            track: mixed(ground, muted, 0.38),
            // A dark slot on a light page is a hole, and a row of them flashes
            // as its faces land, so a light page's slot is a tint of the page. The
            // rows of slots stand at the foot of the page.
            slot: match page.pale {
                true => mixed(page.foot, text, 0.13),
                false => slot(),
            },
            named: match page.pale {
                true => text,
                false => super::muted(),
            },
        }
    }
}

impl Ink {
    /// The colors of the browser's strip over the art of this page, whose
    /// words are dark or light by the art and not by the page. Its parts are
    /// thin or small, so all of them take the strongest color.
    pub fn over(page: &PageColor, dark: bool) -> Self {
        let ink = Self::on(&PageColor {
            pale: dark,
            ..*page
        });
        let strong = |color: Color| mixed(color, ink.text, 0.7);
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
            breath: ink.text,
            rule,
            track: mixed(rule, ink.text, 0.38),
            ..ink
        }
    }

    /// The colors this far, from 0 to 1, of the way to another page's.
    pub fn toward(&self, to: &Self, share: f32) -> Self {
        // The mix of two equal colors can differ from them in the last bit.
        if share >= 1.0 {
            return *to;
        }
        let mix = |from: Color, to: Color| mixed(from, to, share);
        Self {
            text: mix(self.text, to.text),
            muted: mix(self.muted, to.muted),
            faint: mix(self.faint, to.faint),
            accent: mix(self.accent, to.accent),
            mark: mix(self.mark, to.mark),
            breath: mix(self.breath, to.breath),
            rule: mix(self.rule, to.rule),
            track: mix(self.track, to.track),
            slot: mix(self.slot, to.slot),
            named: mix(self.named, to.named),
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
