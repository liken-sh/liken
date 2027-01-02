//! The trailers of a title.
//!
//! The fact `trailer` records which trailers the providers have, as links with a score. The fact
//! `trailerfile` then pulls one of them into the folder `trailers` beside the title, which is where
//! the walk and other players look for it.

mod answers;
mod links;
mod list;
mod names;
mod pool;
mod pull;
mod pulled;
mod score;

#[cfg(test)]
mod runs;
#[cfg(test)]
mod tests;

use super::FactRun;
use crate::catalog::fact::Fact;

pub const RUNS: &[FactRun] = &[
    FactRun {
        fact: Fact::Trailer,
        run: links::run,
    },
    FactRun {
        fact: Fact::TrailerFile,
        run: pulled::run,
    },
];
