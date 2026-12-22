//! The `liken` look, for a program that draws with `iced`.
//!
//! This crate embeds `liken.svg` and `liken.css` from this repository and
//! parses them on first use to get the mark and the palette. It copies no
//! color or coordinate from those files, so the mark on a screen and the mark on a web
//! page stay the same.
//!
//! The canvas, the margins, the type sizes, and the opacities in [`screen`]
//! aren't from the stylesheet, because a screen read from across a room
//! needs different ones from a web page. They are the values that more than
//! one screen draws with. The crate has no layout. Each program places its
//! own elements, and keeps the sizes that only it uses.

pub mod font;
pub mod mark;
pub mod palette;
pub mod pulse;
pub mod screen;
