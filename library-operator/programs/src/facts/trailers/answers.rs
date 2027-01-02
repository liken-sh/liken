//! What each provider says about the trailers of a title, and about the files of one trailer.

pub(super) mod archive;
mod peertube;
mod tmdb;

use volume::ledger::Trailer;
use volume::names::Kind;

use super::list::File;
use super::names;
use super::score::{self, Match, Video};
use crate::facts::Work;
use crate::providers::archive::Archive;
use crate::providers::peertube::PeerTube;
use crate::providers::tmdb::Tmdb;
use crate::providers::{self, Account, Block, Failed};

/// The title that the providers are asked about.
pub struct Asked<'a> {
    pub kind: Kind,
    /// Its id at TMDb, or empty.
    pub tmdb: &'a str,
    pub title: &'a str,
    /// 0 where none is known.
    pub year: i64,
    /// The languages of the household.
    pub languages: &'a [String],
}

pub enum Provider {
    Tmdb(Tmdb),
    PeerTube(PeerTube),
    Archive(Archive),
}

/// The providers of this container that are in `blocks`, in the order of the sources.
pub fn providers_of(work: &Work, blocks: &[&'static Block]) -> Vec<Provider> {
    let of_an_account = |account: &Account| {
        if account.block.name == providers::peertube::BLOCK.name {
            return Provider::PeerTube(PeerTube::new(&work.access, account));
        }
        if account.block.name == providers::archive::BLOCK.name {
            return Provider::Archive(Archive::new(&work.access, account));
        }
        Provider::Tmdb(Tmdb::new(&work.access, account))
    };
    work.accounts(&work.sources(), blocks)
        .iter()
        .map(of_an_account)
        .collect()
}

impl Provider {
    pub fn name(&self) -> &'static str {
        match self {
            Provider::Tmdb(_) => providers::tmdb::BLOCK.name,
            Provider::PeerTube(_) => providers::peertube::BLOCK.name,
            Provider::Archive(_) => providers::archive::BLOCK.name,
        }
    }

    /// The trailers of a title, each with its score, in the order of the answer.
    pub fn trailers(&self, asked: &Asked) -> Result<Vec<Trailer>, Failed> {
        match self {
            Provider::Tmdb(client) => tmdb::trailers(client, asked),
            Provider::PeerTube(client) => peertube::trailers(client, asked),
            Provider::Archive(client) => archive::trailers(client, asked),
        }
    }

    /// The files of one trailer that this provider has itself. TMDb has only links.
    pub fn files(&self, key: &str) -> Result<Vec<File>, Failed> {
        match self {
            Provider::Tmdb(_) => Ok(Vec::new()),
            Provider::PeerTube(client) => peertube::files(client, key),
            Provider::Archive(client) => archive::files(client, key),
        }
    }

    /// Writes one of those files as it arrives, and returns its length.
    pub fn pull(&self, address: &str, into: &mut dyn std::io::Write) -> Result<u64, Failed> {
        let requests = match self {
            Provider::Tmdb(_) => return Ok(0),
            Provider::PeerTube(client) => client.requests(),
            Provider::Archive(client) => client.requests(),
        };
        requests.file_into(
            address,
            into,
            super::pull::PULL_TIME,
            super::list::LARGEST_FILE,
        )
    }
}

/// The trailer with its score and the reason of it, or none where it is of another title.
fn scored(
    trailer: Trailer,
    kind: names::Kind,
    found: Match,
    asked: &Asked,
    unofficial: bool,
) -> Option<Trailer> {
    let video = Video {
        kind,
        language: &trailer.language,
        unofficial,
    };
    let (score, reason) = score::score(&video, found, asked.languages)?;
    Some(Trailer {
        kind: kind.name().to_owned(),
        score,
        reason,
        ..trailer
    })
}
