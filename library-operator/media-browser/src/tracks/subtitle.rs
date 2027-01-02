// The subtitle rule of root plan 90 marks the track that a play will show. The
// rule is in media-screen, because media-operator's command sidecar chooses the
// track of the film with it.

pub use media_screen::tracks::choice::{Choice, choose};
pub use media_screen::tracks::subtitle::{Classified, Role, Track, classify};
