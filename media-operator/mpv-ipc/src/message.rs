//! The `script-message`s between the command sidecar and the display. Each name
//! is the first argument of its message.

/// The sidecar sends the current item's presentation block, as one JSON string.
pub const PRESENTATION: &str = "presentation";

/// The display asks for the current item's block, once, after it registers its
/// observers. mpv keeps no message for a client that connects later, so the
/// sidecar can send the block before the display is there to receive it. The
/// sidecar sends the block again when it receives this message.
pub const PRESENTATION_REQUEST: &str = "liken-presentation-request";

/// The sidecar sends the `Play`'s up-next block, as one JSON string, at the start
/// and each time it sends the presentation again. It sends none for a `Play` with
/// no next work, and the display then draws no offer.
pub const NEXT: &str = "next";

/// The display says that a person accepted the up-next offer. The sidecar then
/// publishes the request of the block.
pub const NEXT_REQUEST: &str = "liken-next";

/// The display asks the sidecar to end the run, when back is pressed with
/// nothing left to close, or while the next `Play` starts. The display doesn't
/// quit mpv itself, because the end of the run must reach the bus before mpv
/// closes the film's surface.
pub const EXIT: &str = "liken-exit";

/// Shows the display and arms the idle hide timer. It does not move focus.
pub const SUMMON: &str = "summon";

/// The sidecar sends each new level of the `Player`'s volume topic. The arguments
/// are the level from 0.0 to 1.0, `yes` or `no` for mute, and `yes` or `no` for
/// whether the display draws the volume row, as in `volume-changed 0.63 no yes`.
/// It doesn't send the retained level that it receives when it subscribes,
/// because that is the volume of a starting pod and not a change that a person
/// made.
pub const VOLUME_CHANGED: &str = "volume-changed";
