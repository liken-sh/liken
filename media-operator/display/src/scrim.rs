//! The two soft black bands behind the overlay's words, one at the top of
//! the screen and one at the bottom. Nothing else in the display shades the
//! film: every other surface is a solid card. The bands are far enough
//! apart that they never meet, so no pixel of the film is under two shades.
//!
//! A band is only as dark as the film under it needs. [`glance`] reads that
//! from the film's preview thumbnails, and [`strength`] holds it while the
//! overlay is up.

use crate::canvas::{Brush, Canvas};
use crate::fade::Fade;

mod band;
pub mod glance;
mod strength;
#[cfg(test)]
pub mod testing;

use band::{Band, Picture};
use glance::Need;
use strength::Strength;

/// The first row that the bottom band touches. A subtitle rises above it,
/// so the band never dims the film's own words.
pub const BOTTOM_START: f32 = band::BOTTOM_START;

/// The bands: how far they have faded in, how dark each one is at its
/// darkest, and their pictures for one output.
#[derive(Debug)]
pub struct Scrims {
    level: Fade,
    top: Strength,
    bottom: Strength,
    pictures: [Option<Picture>; 2],
}

impl Scrims {
    pub fn new(canvas: &Canvas, density: f32) -> Self {
        let mut scrims = Self {
            level: Fade::default(),
            top: Strength::default(),
            bottom: Strength::default(),
            pictures: [None, None],
        };
        scrims.fit(canvas, density);
        scrims
    }

    /// Makes the pictures again for a new surface size or scale factor.
    /// `density` is the output pixels in one logical pixel.
    pub fn fit(&mut self, canvas: &Canvas, density: f32) {
        self.pictures = [Band::top(), Band::bottom()].map(|band| band.picture(canvas, density));
    }

    /// Fades the bands in while words that need them are on the screen, and
    /// out when they leave.
    pub fn show(&mut self, shown: bool) {
        let target = if shown { 1.0 } else { 0.0 };
        self.level.to(target);
    }

    /// Takes what the scene needs. The bands never lighten while they hold
    /// an earlier need.
    pub fn need(&mut self, need: Need) {
        self.top.need(need.top);
        self.bottom.need(need.bottom);
    }

    /// Takes a middle strength for a scene that cannot be read, unless the
    /// bands hold a need already.
    pub fn guess(&mut self) {
        self.top.guess();
        self.bottom.guess();
    }

    /// Lets go of the held strength once the bands are clear, so the next
    /// summon starts from its own scene.
    pub fn release(&mut self) {
        if !self.level.shown() {
            self.forget();
        }
    }

    /// Lets go of the held strength at once, because the film is another
    /// one.
    pub fn forget(&mut self) {
        self.top = Strength::default();
        self.bottom = Strength::default();
    }

    /// How far the bands have faded in. The words that read over them are
    /// never further in than this.
    pub fn level(&self) -> f32 {
        self.level.value()
    }

    /// Whether the bands are fading in or out, and the words with them.
    pub fn fading(&self) -> bool {
        self.level.running()
    }

    pub fn step(&mut self) {
        self.level.step();
        self.top.step();
        self.bottom.step();
    }

    /// Whether another tick would change what the bands draw.
    pub fn moving(&self) -> bool {
        self.fading() || self.level.shown() && (self.top.moving() || self.bottom.moving())
    }

    /// Whether the bands draw anything.
    pub fn draws(&self) -> bool {
        self.level.value() * self.top.value().max(self.bottom.value()) > 0.0
    }

    pub fn draw(&self, brush: &mut Brush<'_>) {
        for (picture, strength) in self.pictures.iter().zip([self.top, self.bottom]) {
            let alpha = self.level.value() * strength.value();
            if let Some(picture) = picture.as_ref().filter(|_| alpha > 0.0) {
                brush.at_fade(alpha, |brush| picture.draw(brush));
            }
        }
    }
}
