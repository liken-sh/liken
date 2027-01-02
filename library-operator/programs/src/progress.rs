//! The recorder, the only writer of the watch history of a namespace. It hears on the bus where each
//! Play is, who watches, and what people mark and recommend, writes the rows, and says what it wrote.
//! Each namespace has one.
//!
//! The bus keeps a message until the recorder clears or answers it, and the recorder does so only
//! once other nodes have the rows. So a recorder that ends at any time loses nothing: the next one
//! gets the message again.

mod attempts;
mod bus;
mod history;
mod outside;
mod plays;
mod press;
mod recorder;
mod start;
mod totals;

#[cfg(test)]
mod replay;
#[cfg(test)]
mod tests;

use progress::{PlaybackTopics, Topics};

use crate::Program;
use crate::modes::Mode;

pub const MODE: Mode = Mode {
    name: "progress",
    does: "Records what people watch, mark, and recommend.",
    run,
};

const DATABASE_VARIABLE: &str = "LIBRARY_PROGRESS_DATABASE";
const DATABASE_NAME_VARIABLE: &str = "LIBRARY_PROGRESS_DATABASE_NAME";
/// `true` while the claim of an earlier release's store is there. The watch history can be in that
/// claim still, so the recorder records nothing until the Database has a play.
const WAITS_VARIABLE: &str = "LIBRARY_PROGRESS_WAITS_FOR_IMPORT";

/// What the operator gives the recorder in its environment.
struct Settings {
    /// The directory of the Database, and its name.
    directory: String,
    database: String,
    waits_for_import: bool,
    namespace: String,
    catalog: String,
    broker: String,
    topics: Topics,
    playback: PlaybackTopics,
}

impl Settings {
    fn of(program: &Program) -> Result<Self, String> {
        let environment = &program.environment;
        let directory = environment.required(
            DATABASE_VARIABLE,
            "the directory of the progress store's Database",
        )?;
        let or = |variable: &str, default: &str| match environment.text(variable) {
            "" => default.to_owned(),
            stated => stated.to_owned(),
        };
        let namespace = environment.text("LIBRARY_NAMESPACE").to_owned();
        Ok(Self {
            directory: directory.to_owned(),
            database: environment.text(DATABASE_NAME_VARIABLE).to_owned(),
            waits_for_import: environment.text(WAITS_VARIABLE) == "true",
            catalog: environment.text("LIBRARY_CATALOG_NAME").to_owned(),
            broker: environment.text("LIBRARY_BUS_ADDRESS").to_owned(),
            topics: Topics::new(or("LIBRARY_TOPIC_BASE", "liken/library"), &namespace),
            playback: PlaybackTopics::new(
                &or("LIBRARY_MEDIA_TOPIC_BASE", "liken/media"),
                &namespace,
            ),
            namespace,
        })
    }
}

fn run(program: &Program) -> Result<(), String> {
    let settings = Settings::of(program)?;
    program.log.line(&format!(
        "recording the progress of {} to the Database {}",
        settings.namespace, settings.database
    ));
    bus::serve(program, &settings)
}
