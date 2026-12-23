// Art lives on the volume, not in the catalog, so the views ask for
// it through this seam and draw a placeholder until it arrives.

use std::path::PathBuf;

use crate::catalog::dialogue::Moment;
use crate::harness::Waker;

// Below the seam: a bounded cache that decodes art files into RGBA
// buffers at the size they are drawn, and the adapter that wraps those
// buffers in the handles the views draw.
mod cache;
mod decode;
mod disk;
mod image;
mod key;
mod queue;
pub mod store;
// The frames Jellyfin cuts from each video, which a card of a line of
// dialogue draws.
mod trickplay;
pub mod volumes;

#[cfg(test)]
mod tests;

pub use image::Image;
pub use store::ArtCounts;

/// How a decode fills the box it is asked for.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Fit {
    /// Scale to cover the box and crop the overflow at its center. A poster
    /// slot is drawn at the poster's own ratio, so the crop takes nothing.
    Cover,
    /// Scale to fit inside the box at the art's own ratio, so the whole
    /// image survives. The answer is no larger than the box.
    Contain,
    /// Cut one frame, by its number, out of the directory of preview images
    /// the art path names, and scale it the way `Cover` does.
    Frame(u32),
}

/// What a store has of a frame a view asked for. A frame falls back to the
/// title's own art, so a view must know one that is on its way from one
/// that will not come.
#[derive(Clone, Debug, PartialEq)]
pub enum Shown {
    Ready(Image),
    /// The decode is queued, and the store wakes the loop when it lands.
    Waiting,
    /// The video has no such frame, or this store reads none.
    Missing,
}

/// The art store the views draw from.
///
/// `art` is the catalog's art path, relative to the library root, and
/// `width` and `height` are the pixels the art is drawn at, so the
/// store decodes and scales once per drawn size and holds the results
/// under a bound. `None` says the art is not decoded yet, or the item
/// has no art; the views draw a placeholder and ask again on a later
/// frame. A store that decodes in the background wakes the loop when
/// art lands, so the next ask finds it.
pub trait Art {
    /// The art for one item at the size it is drawn.
    fn covered(&mut self, library: &str, art: &str, width: u32, height: u32) -> Option<Image>;

    /// The window's physical size, and how many physical pixels one
    /// logical pixel spans. Every size a view asks for is logical, and a
    /// store decodes at the physical size under it, so a 4K panel at scale
    /// 2 draws art at its own resolution. The physical size bounds the
    /// store's memory, because the art of one page grows with the window.
    /// A store with nothing to decode ignores both.
    fn scaled(&mut self, _physical: (u32, u32), _scale: f32) {}

    /// The art fitted inside the box at its own ratio. A logo is wide and
    /// would lose its ends to a cover crop. A store with no fit answers
    /// nothing.
    fn fitted(&mut self, _library: &str, _art: &str, _width: u32, _height: u32) -> Option<Image> {
        None
    }

    /// The frame of one moment of a video, scaled to cover the box. A store
    /// that reads no preview images holds none.
    fn moment(&mut self, _library: &str, _moment: &Moment, _width: u32, _height: u32) -> Shown {
        Shown::Missing
    }

    /// True once when a decode landed since the last call, so the
    /// harness redraws the frame that asked for the art.
    /// The answer says nothing about the catalog and never asks the
    /// source to read the rows again.
    fn delivered(&mut self) -> bool {
        false
    }

    /// Disk-cache hits and source decode attempts for this run.
    fn counts(&self) -> ArtCounts {
        ArtCounts::default()
    }

    /// The bytes the in-memory decode cache holds right now, or nothing
    /// where the store keeps no such cache, such as the sample art a run
    /// with no catalog draws.
    fn cache_bytes(&self) -> Option<usize> {
        None
    }

    /// The path of one file of a library's volume on this machine, or nothing where the store holds no root for that library
    /// or the path leaves its root. A page reads a file the catalog names
    /// but does not hold, such as a person's biography, through the same
    /// roots the art resolves against. A store over no volume answers
    /// nothing.
    fn file(&self, _library: &str, _path: &str) -> Option<PathBuf> {
        None
    }

    /// Take the handle that wakes the loop, for a store that decodes in
    /// the background. A store that answers on the calling thread takes
    /// it and does nothing.
    fn wake_by(&mut self, _wake: Waker) {}
}
