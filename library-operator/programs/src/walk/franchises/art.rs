//! Fetches the pictures that the files of a repository link to. Each one lands under the name that
//! Kodi has for its kind. The ledger `art` has the link of each file, so the program asks for a
//! picture once for each link. A picture without an entry there is the owner's, and it stays.

use std::io::Read;
use std::path::Path;
use std::time::Duration;

use volume::franchise::{ART, Franchise};
use volume::ledger::Item;
use volume::{Ledger, Time, Volume, read_ledger};

use super::{file_of, folders};
use crate::clock::Clock;
use crate::http::{Request, Transport};
use crate::log::Log;
use crate::opaque::opaque_path;
use crate::walk::listing::is_file;

const FACT: &str = "art";
/// Wikimedia refuses a request that does not say who sends it.
const USER_AGENT: &str = "liken-library-operator (+https://liken.sh/library/)";
const WITHIN: Duration = Duration::from_secs(30);
/// Far more than any poster has.
const LARGEST: usize = 20 << 20;

/// What a picture that is there can end with, and what the type of an answer gives it.
const ENDS: [&str; 3] = [".jpg", ".jpeg", ".png"];
const TYPES: [(&str, &str); 2] = [("image/jpeg", ".jpg"), ("image/png", ".png")];

/// One franchise, and everything that a fetch of its pictures needs.
struct Fetch<'a> {
    name: &'a str,
    folder: &'a Path,
    ledger: Ledger,
    volume: &'a Volume,
    transport: &'a dyn Transport,
    clock: &'a Clock,
    log: &'a Log,
}

/// Fetches the pictures of every franchise, and returns how many it wrote. A picture that it can't
/// fetch is one for the next scan, and the walk goes on without it.
pub fn fetch_art(
    repository: &Path,
    art: &Path,
    volume: &Volume,
    transport: &dyn Transport,
    clock: &Clock,
    log: &Log,
) -> usize {
    let names = match folders(repository) {
        Ok(names) => names,
        Err(error) => {
            log.line(&format!("could not read the checkout for its art: {error}"));
            return 0;
        }
    };
    let mut wrote = 0;
    for name in names {
        let Ok(Some(Ok(franchise))) = file_of(repository, &name) else {
            continue;
        };
        let links = links(&franchise);
        if links.is_empty() {
            continue;
        }
        let folder = art.join(&name);
        let ledger = match read_ledger(&folder, FACT) {
            Ok(ledger) => ledger,
            Err(error) => {
                let name = opaque_path("", &name);
                log.line(&format!("could not read the art ledger of {name}: {error}"));
                continue;
            }
        };
        let fetch = Fetch {
            name: &name,
            folder: &folder,
            ledger,
            volume,
            transport,
            clock,
            log,
        };
        for (base, link) in links {
            wrote += usize::from(fetch.one(base, link));
        }
    }
    wrote
}

impl Fetch<'_> {
    /// Fetches one picture, and says whether it wrote it.
    fn one(&self, base: &str, link: &str) -> bool {
        let held = ENDS
            .map(|end| format!("{base}{end}"))
            .into_iter()
            .find(|name| is_file(&self.folder.join(name)).unwrap_or_default());
        let entry = self.ledger.item_at(base);
        if held.is_some() && entry.is_none_or(|item| item.source == link) {
            return false;
        }
        let name = opaque_path("", self.name);
        let (picture, end) = match self.picture(link) {
            Ok(picture) => picture,
            Err(why) => {
                self.log
                    .line(&format!("could not read the {base} of {name}: {why}"));
                return false;
            }
        };
        let target = format!("{base}{end}");
        if let Err(error) = self.volume.write_into(self.folder, &target, &picture) {
            self.log
                .line(&format!("could not write the {base} of {name}: {error}"));
            return false;
        }
        if let Some(held) = held.filter(|held| *held != target) {
            self.log.line(&format!(
                "the {base} of {name} is now {target}, and {held} stands beside it"
            ));
        }
        let noted = self.volume.update_ledger(self.folder, FACT, |ledger| {
            ledger.note_item(Item {
                path: base.to_owned(),
                source: link.to_owned(),
                written: Time::from(self.clock.now()),
                ..Item::default()
            });
        });
        if let Err(error) = noted {
            self.log.line(&format!(
                "wrote {target} of {name} and could not record the link it came from: {error}"
            ));
        }
        true
    }

    /// The bytes behind a link, and how the name of their file ends. The type is that of the answer,
    /// because a link promises none.
    fn picture(&self, link: &str) -> Result<(Vec<u8>, &'static str), String> {
        let mut request = Request::get(link, WITHIN);
        request.headers.push(("user-agent", USER_AGENT.to_owned()));
        let mut answer = self.transport.send(&request)?;
        if !answer.is_success() {
            return Err(format!("the host answered {}", answer.status));
        }
        let mut picture = Vec::new();
        let limit = u64::try_from(LARGEST + 1).unwrap_or(u64::MAX);
        let read = answer.body.by_ref().take(limit).read_to_end(&mut picture);
        read.map_err(|error| error.to_string())?;
        if picture.len() > LARGEST {
            return Err(format!("the host answered more than {LARGEST} bytes"));
        }
        let of = answer.header("content-type").unwrap_or_default();
        let of = of.split(';').next().unwrap_or_default().trim();
        let known = TYPES.iter().find(|(name, _)| *name == of);
        let (_, end) = known.ok_or_else(|| {
            format!("the host answered {of:?}, which is neither a jpeg nor a png")
        })?;
        Ok((picture, end))
    }
}

/// The links of a file, each with the name that its picture has without the end. The names are those
/// of the pictures of a film.
pub(super) fn links(franchise: &Franchise) -> Vec<(&'static str, &str)> {
    let link = |kind: &'static str| {
        let name = if kind == "logo" { "clearlogo" } else { kind };
        Some((name, franchise.art.get(kind)?.as_str()))
    };
    ART.into_iter().filter_map(link).collect()
}
