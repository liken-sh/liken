//! The accounts of a container: which providers it can ask, and what a client of one needs.

use std::sync::Arc;
use std::time::Duration;

use super::{Counted, Requests, Settings};
use crate::catalog::fact::Fact;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::environment::Environment;
use crate::http::{Key, Transport};

/// Whether an account of a provider has a key.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum NeedsKey {
    Required,
    /// An account without a key is still one, and the provider then answers fewer requests.
    Optional,
    No,
}

/// What is the same for every account of one provider. Each module of a provider has its own.
#[derive(Debug)]
pub struct Block {
    /// The name in the spec of a `MetadataProvider`.
    pub name: &'static str,
    /// The address, and empty for a provider with many servers, where `endpoint` is set.
    pub base: &'static str,
    /// The time between two requests. It is at or under what the provider publishes.
    pub pace: Duration,
    pub key: NeedsKey,
    /// Whether the account names the address of its server.
    pub endpoint: bool,
    pub facts: &'static [Fact],
    /// The facts that it answers only where no source before it did, because its answer is a
    /// smaller set than theirs.
    pub fallback: &'static [Fact],
}

impl Block {
    pub fn serves(&self, fact: Fact) -> bool {
        self.facts.contains(&fact)
    }

    /// The account of a provider that takes no key and has one address.
    pub fn account(&'static self) -> Account {
        Account {
            block: self,
            base: self.base.to_owned(),
            key: String::new(),
        }
    }
}

/// One provider that a container can ask.
#[derive(Clone)]
pub struct Account {
    pub block: &'static Block,
    pub base: String,
    /// Empty where the account has none.
    pub key: String,
}

/// The accounts of these blocks, in the order of the sources of the Library. The operator gives a
/// container the key of a source as `TMDB_TOKEN`, and its address as `PEERTUBE_ENDPOINT`. A source
/// whose key or address did not reach the container is not asked.
pub fn accounts(
    environment: &Environment,
    sources: &[String],
    blocks: &[&'static Block],
) -> Vec<Account> {
    let of_a_source = |source: &String| {
        let block = blocks.iter().find(|block| block.name == source)?;
        let given = |what: &str| {
            environment
                .text(&format!("{}_{what}", block.name.to_uppercase()))
                .to_owned()
        };
        let key = match block.key {
            NeedsKey::No => String::new(),
            NeedsKey::Required | NeedsKey::Optional => given("TOKEN"),
        };
        let base = if block.endpoint {
            given("ENDPOINT")
        } else {
            block.base.to_owned()
        };
        if base.is_empty() || (block.key == NeedsKey::Required && key.is_empty()) {
            return None;
        }
        Some(Account { block, base, key })
    };
    sources.iter().filter_map(of_a_source).collect()
}

/// What every client of a provider sends through.
#[derive(Clone)]
pub struct Access {
    pub transport: Arc<dyn Transport>,
    pub clock: Clock,
    pub ending: Ending,
    /// Counts each request for the metrics of the run.
    pub counted: Arc<dyn Fn(&Counted) + Send + Sync>,
}

impl Access {
    /// The requests of one account, with the key where its provider wants it.
    pub fn requests(
        &self,
        account: &Account,
        key: Option<Key>,
        headers: Vec<(&'static str, String)>,
    ) -> Requests {
        let settings = Settings {
            provider: account.block.name,
            base: account.base.clone(),
            key,
            headers,
            pace: account.block.pace,
        };
        let counted = self.counted.clone();
        Requests::new(
            settings,
            self.transport.clone(),
            self.clock.clone(),
            self.ending.clone(),
        )
        .counting(move |request| counted(request))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const fn block(name: &'static str, base: &'static str, key: NeedsKey, endpoint: bool) -> Block {
        Block {
            name,
            base,
            pace: Duration::ZERO,
            key,
            endpoint,
            facts: &[Fact::Trailer],
            fallback: &[],
        }
    }

    static KEYED: Block = block(
        "tmdb",
        "https://tmdb.example.org",
        NeedsKey::Required,
        false,
    );
    static OPEN: Block = block(
        "archive",
        "https://archive.example.org",
        NeedsKey::No,
        false,
    );
    static SERVER: Block = block("peertube", "", NeedsKey::No, true);
    static EITHER: Block = block(
        "theintrodb",
        "https://marks.example.org",
        NeedsKey::Optional,
        false,
    );

    fn asked<const N: usize>(
        sources: &[&str],
        variables: [(&str, &str); N],
    ) -> Vec<(&'static str, String, String)> {
        let environment = Environment::from(variables);
        let sources: Vec<String> = sources.iter().map(ToString::to_string).collect();
        accounts(&environment, &sources, &[&OPEN, &KEYED, &SERVER, &EITHER])
            .into_iter()
            .map(|account| (account.block.name, account.base, account.key))
            .collect()
    }

    #[test]
    fn the_accounts_are_in_the_order_of_the_sources() {
        let variables = [
            ("TMDB_TOKEN", "k1"),
            ("PEERTUBE_ENDPOINT", "https://videos.example.org"),
        ];
        let found = asked(
            &["theintrodb", "peertube", "tmdb", "omdb", "archive"],
            variables,
        );
        let names: Vec<_> = found.iter().map(|(name, ..)| *name).collect();
        assert_eq!(names, ["theintrodb", "peertube", "tmdb", "archive"]);
        assert_eq!(found[0].2, "");
        assert_eq!(found[1].1, "https://videos.example.org");
        assert_eq!(found[2].2, "k1");
    }

    #[test]
    fn a_source_without_its_key_or_its_address_is_not_asked() {
        assert_eq!(asked(&["tmdb", "peertube"], [("ARCHIVE_TOKEN", "k")]), []);
    }

    #[test]
    fn a_block_serves_its_facts() {
        assert!(OPEN.serves(Fact::Trailer));
        assert!(!OPEN.serves(Fact::Poster));
    }
}
