//! Where an old session has sound, from `GET /sounds` of the player (`recorder/PLAYER.md`).
//! Somebody who opens the session as a song waits for it, and gets a layer for each input
//! that has any.

use std::collections::{BTreeMap, HashMap};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::Deserialize;
use tokio::time::{sleep, timeout};

use super::http::{Client, Task, query, status_words};
use super::{Log, Tell, lock, read_first};

/// How long the player has. A session from before `overview.jsonl` has only its files, and
/// two hours of 18 channels take minutes.
const PATIENCE: Duration = Duration::from_secs(600);

/// The wait after a failure. Nothing tells a client when a player can read again.
const RETRY: Duration = Duration::from_secs(2);

const FAILURE: &str = "Couldn't tell which inputs have sound: ";

/// The files of a session, and those with the notes of its Sequencers.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Session {
    pub uid: String,
    /// Is empty before the archive has one.
    pub directory: String,
    /// Is empty in a session without the notes of Sequencers.
    pub pods: String,
    pub pods_directory: String,
}

impl Session {
    fn query(&self) -> String {
        let fields = [
            ("directory", &self.directory),
            ("pods", &self.pods),
            ("podsDirectory", &self.pods_directory),
            ("recording", &self.uid),
        ];
        let known = fields
            .into_iter()
            .filter(|(name, value)| !value.is_empty() || *name == "recording")
            .filter(|(name, _)| *name != "podsDirectory" || !self.pods.is_empty());
        query(
            &known
                .map(|(name, value)| (name, value.as_str()))
                .collect::<Vec<_>>(),
        )
    }
}

/// The first and the last frame of a track that has sound, and the first one that somebody
/// hears.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Span {
    pub from: i64,
    pub to: i64,
    pub heard: i64,
}

/// What the player found.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Found {
    /// By the name of the track.
    pub spans: BTreeMap<String, Span>,
    /// How many frames after its note a Sequencer sounds. It is 0 when the player doesn't
    /// know.
    pub delay: i64,
    /// The player ended the search early, so another one can find a delay, or a better one.
    /// The answer is for this opening of the session only.
    unfinished: bool,
}

/// The answer of the player.
#[derive(Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
struct Sounds {
    sounds: BTreeMap<String, Sound>,
    delay: i64,
    delay_unfinished: bool,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Sound {
    from: i64,
    to: i64,
    /// Is absent when the player couldn't read that second again, and from a player that has
    /// no such field.
    heard: Option<i64>,
}

#[derive(Default)]
struct Known {
    /// The answers by the UID of the session. A session that is over never changes.
    found: HashMap<String, Arc<Found>>,
    /// The session and the player of the request that runs.
    asked: Option<(String, String)>,
    /// The reason of the last failure, and its session.
    failed: String,
    why: String,
}

#[derive(Clone)]
struct Asker {
    client: Client,
    tell: Tell,
    log: Log,
    known: Arc<Mutex<Known>>,
}

/// Asks about the session that is open, and about no other one.
pub struct SoundFinder {
    asker: Asker,
    asking: Mutex<Option<Task>>,
}

/// Why there are no sounds. When it's final, another request would get the same answer.
struct Refusal {
    why: String,
    is_final: bool,
}

impl SoundFinder {
    #[must_use]
    pub fn new(client: &Client, tell: Tell, log: Log) -> Self {
        Self {
            asker: Asker {
                client: client.patient(PATIENCE),
                tell,
                log,
                known: Arc::default(),
            },
            asking: Mutex::default(),
        }
    }

    /// Asks the player at an address about a session, until there is an answer or until the
    /// next call is about another one. It returns at once.
    pub fn find(&self, address: &str, session: Option<&Session>) {
        let mut known = lock(&self.asker.known);
        known.found.retain(|uid, found| {
            !found.unfinished || session.is_some_and(|session| session.uid == *uid)
        });
        let session = session
            .filter(|session| !address.is_empty() && !known.found.contains_key(&session.uid));
        let asked = session.map(|session| (session.uid.clone(), address.to_owned()));
        if asked == known.asked {
            return;
        }
        known.asked = asked;
        *lock(&self.asking) = session.map(|session| {
            let asker = self.asker.clone();
            let (address, session) = (address.to_owned(), session.clone());
            Task(tokio::spawn(async move {
                while !asker.ask(&address, &session).await {
                    sleep(RETRY).await;
                }
            }))
        });
    }

    /// Returns what is known about a session, or why nothing is. The reason is empty before the
    /// player failed.
    pub fn take(&self, uid: &str) -> Result<Arc<Found>, String> {
        let known = lock(&self.asker.known);
        if let Some(found) = known.found.get(uid) {
            return Ok(found.clone());
        }
        Err(if known.failed == uid {
            known.why.clone()
        } else {
            String::new()
        })
    }
}

impl Asker {
    /// Sends one request, and returns false when it has to go out again.
    async fn ask(&self, address: &str, session: &Session) -> bool {
        let isnt_responding = Refusal {
            why: format!("{FAILURE}the player isn't responding"),
            is_final: false,
        };
        let answered = timeout(PATIENCE, self.request(address, &session.query()))
            .await
            .unwrap_or(Err(isnt_responding));
        let is_final = match answered {
            Ok(found) => {
                let mut known = lock(&self.known);
                known.found.insert(session.uid.clone(), Arc::new(found));
                true
            }
            Err(Refusal { why, is_final }) => {
                let news = {
                    let mut known = lock(&self.known);
                    let news = (&known.failed, &known.why) != (&session.uid, &why);
                    (known.failed, known.why) = (session.uid.clone(), why.clone());
                    news
                };
                if news {
                    (self.log)(why);
                }
                is_final
            }
        };
        (self.tell)();
        is_final
    }

    async fn request(&self, address: &str, query: &str) -> Result<Found, Refusal> {
        let refusal = |why: &str, is_final| Refusal {
            why: format!("{FAILURE}{why}"),
            is_final,
        };
        let mut answer = self
            .client
            .get(address, &format!("/sounds?{query}"))
            .await
            .map_err(|_| refusal("the player isn't responding", false))?;
        match answer.status.as_u16() {
            200 => {}
            404 => return Err(refusal("it isn't in the archive", true)),
            503 => return Err(refusal("the player is busy", false)),
            status => {
                let said = answer.said().await;
                let said = String::from_utf8_lossy(&said);
                let words = status_words(answer.status);
                let why = format!("the player answered with {words}: {}", said.trim());
                return Err(refusal(&why, status == 400));
            }
        }
        let body = answer.whole().await;
        let said: Sounds =
            read_first(&body).map_err(|_| refusal("the reply was cut off", false))?;
        let spans = said.sounds.into_iter().map(|(track, sound)| {
            let span = Span {
                from: sound.from,
                to: sound.to,
                heard: sound.heard.unwrap_or(sound.from),
            };
            (track, span)
        });
        Ok(Found {
            spans: spans.collect(),
            delay: said.delay,
            unfinished: said.delay_unfinished,
        })
    }
}
