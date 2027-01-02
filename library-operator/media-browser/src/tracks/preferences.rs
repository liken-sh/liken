// The `Player`'s language preferences, as library-operator resolves them
// for the browser. The operator resolves each field from the `Player` and
// then from the household's `MediaPreferences`, the way media-operator
// does for a `Play`, and writes the result as JSON into the browser's
// environment. A `Play` can state its own preferences too, but no `Play`
// exists while a person reads a page, so a play that overrides them can
// take other tracks than the page marks.

pub use media_screen::tracks::preferences::{AUTO, AVOID, ON, PREFER, Preferences};

/// The variable library-operator writes the preferences into.
pub const VARIABLE: &str = "LIBRARY_MEDIA_PREFERENCES";
