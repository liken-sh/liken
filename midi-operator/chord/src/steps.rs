//! Short names of the steps, for the tables of the shapes and the kinds.

use crate::{Fifth, Seventh, Third};

/// The notes of a chord above its root.
pub(crate) type Steps = (Option<Third>, Option<Fifth>, Option<Seventh>);

pub(crate) const NO_THIRD: Option<Third> = None;
pub(crate) const SECOND: Option<Third> = Some(Third::Second);
pub(crate) const MINOR: Option<Third> = Some(Third::Minor);
pub(crate) const MAJOR: Option<Third> = Some(Third::Major);
pub(crate) const FOURTH: Option<Third> = Some(Third::Fourth);
pub(crate) const FLAT: Fifth = Fifth::Diminished;
pub(crate) const PERFECT: Fifth = Fifth::Perfect;
pub(crate) const SHARP: Fifth = Fifth::Augmented;
pub(crate) const TRIAD: Option<Seventh> = None;
pub(crate) const SIXTH: Option<Seventh> = Some(Seventh::Sixth);
pub(crate) const SEVENTH: Option<Seventh> = Some(Seventh::Minor);
pub(crate) const MAJOR_SEVENTH: Option<Seventh> = Some(Seventh::Major);
