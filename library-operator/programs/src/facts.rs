//! The phases of a library's Job that fill what the catalog lacks: the ids of a title, its `.nfo`
//! file, its pictures, its people, and what is measured in its videos.
//!
//! A phase is one container, and it runs one or more facts. A fact reads its gap from the catalog,
//! works on each title or file in it, writes the files on the volume, and notes an attempt for
//! each, also where it found nothing.

mod arrival;
mod art;
mod color;
mod columns;
pub mod contributors;
mod dialogue;
mod identity;
mod imdb;
mod keywords;
mod marks;
mod nfo;
mod phase;
pub mod probe;
mod rows;
mod tallies;
mod trailers;
mod work;

#[cfg(test)]
mod recorded;
#[cfg(test)]
pub(crate) mod testing;

use std::sync::Arc;

pub use work::{SELF, Title, Work};

use crate::Program;
use crate::catalog::Catalog;
use crate::catalog::fact::Fact;
use crate::modes::Mode;
use crate::walk::Folders;
use phase::Phase;

pub const MODE: Mode = Mode {
    name: "facts",
    does: "Fills what the catalog lacks, for the facts that LIBRARY_FACTS names.",
    run,
};

/// The facts of this container, in the order in which they run.
const FACTS_VARIABLE: &str = "LIBRARY_FACTS";

/// One fact, and one pass over its gap.
///
/// An error ends the phase, which then says so in its mark, and its work waits for the next Job. An
/// error at one title is an attempt with the result `error`, and the pass goes on.
pub struct FactRun {
    pub fact: Fact,
    pub run: fn(&Arc<Work>) -> Result<(), String>,
}

/// Every fact that a container can run, by the module that has it.
const GROUPS: &[&[FactRun]] = &[
    arrival::RUNS,
    identity::RUNS,
    nfo::RUNS,
    imdb::RUNS,
    keywords::RUNS,
    contributors::RUNS,
    art::RUNS,
    color::RUNS,
    trailers::RUNS,
    probe::RUNS,
    dialogue::RUNS,
    marks::RUNS,
];

fn run(program: &Program) -> Result<(), String> {
    let facts = named(&program.environment.names(FACTS_VARIABLE))?;
    let catalog = Catalog::of_the_container(program)?;
    Phase::of(program)?.run(
        program,
        catalog,
        Folders::of_the_container(&program.environment),
        &facts,
    )
}

/// The facts with these names. A name that this program does not know is an error before anything
/// is written, because the pod then asks for work that its image cannot do.
fn named(names: &[String]) -> Result<Vec<&'static FactRun>, String> {
    if names.is_empty() {
        return Err(format!("{FACTS_VARIABLE} names no fact"));
    }
    let of_the_name = |name: &String| {
        let fact = Fact::named(name);
        GROUPS
            .iter()
            .flat_map(|group| group.iter())
            .find(|run| Some(run.fact) == fact)
            .ok_or_else(|| format!("{FACTS_VARIABLE} names {name}, which this image does not run"))
    };
    names.iter().map(of_the_name).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_facts_run_in_the_order_of_their_names() {
        let names = ["arrival".to_owned(), "arrival".to_owned()];
        let facts: Vec<_> = named(&names).unwrap().iter().map(|run| run.fact).collect();
        assert_eq!(facts, [Fact::Arrival, Fact::Arrival]);
    }

    /// The operator's own test proves that its containers ask for these facts and no others.
    #[test]
    fn the_facts_are_those_that_the_containers_run() {
        #[derive(serde::Deserialize)]
        struct Containers {
            facts: Vec<String>,
        }
        let text = include_str!("../testdata/containers.json");
        let containers: Containers = serde_json::from_str(text).unwrap();
        let mut facts: Vec<_> = GROUPS
            .iter()
            .flat_map(|group| group.iter())
            .map(|run| run.fact.name())
            .collect();
        facts.sort_unstable();
        assert_eq!(facts, containers.facts);
    }

    #[test]
    fn a_container_without_a_fact_that_it_can_run_is_an_error() {
        for (names, want) in [
            (vec![], "LIBRARY_FACTS names no fact"),
            (
                vec!["arrival".to_owned(), "trickplay".to_owned()],
                "LIBRARY_FACTS names trickplay, which this image does not run",
            ),
            (
                vec!["colour".to_owned()],
                "LIBRARY_FACTS names colour, which this image does not run",
            ),
        ] {
            assert_eq!(named(&names).map(|_| ()).unwrap_err(), want);
        }
    }
}
