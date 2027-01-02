// The recommendations a person sends from the page of a title. The browser
// publishes each press retained on a topic of its own, and the progress role
// writes it to the progress store. `recommendation.rs` of the crate
// `progress` holds the same shape.
//
// The bus sends a press until the broker has it. But a broker without storage
// loses what it retained when it restarts, and the progress role may not have
// read the press by then. So the browser keeps each press until its own copy
// of the store has it, draws the page from it meanwhile, and publishes it
// again when a new session of the bus starts. A press that arrives twice
// writes nothing twice.

use media_screen::Bus;
use serde_json::{Value, json};

use crate::catalog::recommend::{Act, Kind, Press, Room};
use crate::catalog::{Selection, Source};

/// What the picker sends: the title, the room, and everyone who is chosen
/// when a person presses the link at its foot.
#[derive(Debug, Clone)]
pub struct Choice<'a> {
    pub library: &'a str,
    pub id: &'a str,
    pub kind: Kind,
    pub room: &'a Room,
    /// The people chosen, the ones who had the recommendation before too.
    pub chosen: &'a [String],
}

/// What became of a choice.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Sent {
    /// The choice changes nothing.
    Unchanged,
    /// The press could not go out, for this reason, and nothing holds it.
    Not(&'static str),
    /// The press went to the bus: how many people the title is now
    /// recommended to, and how many lost it.
    Sent { given: usize, taken: usize },
}

/// Where this browser publishes its presses, and every press its copy of the
/// store does not have yet.
#[derive(Debug, Default)]
pub struct Presses {
    branch: String,
    player: String,
    held: Vec<Press>,
}

impl Presses {
    /// `branch` is the branch of the topic tree that the operator names in
    /// `LIBRARY_RECOMMENDATIONS_TOPIC`, and `player` is the `Player` whose
    /// screen this is.
    pub fn new(branch: String, player: String) -> Self {
        Self {
            branch,
            player,
            held: Vec::new(),
        }
    }

    /// Send what a choice changes: one press for the people who are new to
    /// it, and one that takes back the rows of the people who left it. The
    /// source draws both from here on, before the store has either.
    /// `version` is the version of this press from the browser's position
    /// clock, and `at` is its Unix second.
    pub fn choose(
        &mut self,
        source: &mut dyn Source,
        bus: Option<&dyn Bus>,
        choice: &Choice<'_>,
        version: &str,
        at: i64,
    ) -> Sent {
        let stands = source.recommendations(choice.library, choice.id, choice.room);
        let has = |person: &String| stands.to.iter().any(|given| given.person == *person);
        let to: Vec<String> = choice
            .room
            .absent()
            .into_iter()
            .filter(|person| choice.chosen.contains(person) && !has(person))
            .collect();
        let gone: Vec<_> = stands
            .to
            .iter()
            .filter(|given| !choice.chosen.contains(&given.person))
            .collect();
        let sent = Sent::Sent {
            given: to.len(),
            taken: gone.len(),
        };
        if to.is_empty() && gone.is_empty() {
            return Sent::Unchanged;
        }
        let Some(bus) = bus else {
            return Sent::Not("this run has no bus");
        };
        if self.branch.is_empty() {
            return Sent::Not("the operator named no recommendations topic");
        }

        let mut acts = Vec::new();
        if !gone.is_empty() {
            let rows = gone.iter().flat_map(|given| given.pairs.clone()).collect();
            acts.push(("withdraw", Act::Withdraw { rows }));
        }
        if !to.is_empty() {
            let aliases = source
                .identity(choice.library, &whole(choice.kind, choice.id))
                .aliases;
            if aliases.is_empty() {
                return Sent::Not("the catalog holds no alias for it");
            }
            let from = choice.room.here.clone();
            acts.push((
                "recommend",
                Act::Recommend {
                    kind: choice.kind,
                    from,
                    to,
                    aliases,
                },
            ));
        }
        for (word, act) in acts {
            let press = Press {
                name: format!("{word}-{}-{version}", self.player),
                work: (choice.library.to_string(), choice.id.to_string()),
                player: self.player.clone(),
                at,
                act,
            };
            self.publish(bus, &press);
            self.held.push(press);
        }
        source.hold(&self.held);
        sent
    }

    /// Publish every press the store does not have yet again, which the
    /// browser calls when a session of the bus starts.
    pub fn republish(&self, bus: &dyn Bus) {
        for press in &self.held {
            self.publish(bus, press);
        }
    }

    /// Drop every press the store now has. The browser calls it when the
    /// source names a touched recommendation, or a progress change that no
    /// row names. The answer is whether it dropped one.
    pub fn settle(&mut self, source: &mut dyn Source) -> bool {
        let before = self.held.len();
        self.held.retain(|press| !source.recorded(press));
        let dropped = self.held.len() < before;
        if dropped {
            source.hold(&self.held);
        }
        dropped
    }

    /// The presses the store does not have yet.
    pub fn held(&self) -> &[Press] {
        &self.held
    }

    fn publish(&self, bus: &dyn Bus, press: &Press) {
        bus.record(&topic(&self.branch, &press.name), payload(press));
    }
}

/// Each press needs its own retained topic, so a second press cannot replace
/// a first that no progress role has read.
pub fn topic(branch: &str, name: &str) -> String {
    format!("{branch}/{name}")
}

/// The press as bytes.
pub fn payload(press: &Press) -> Vec<u8> {
    let mut message = match &press.act {
        Act::Recommend {
            kind,
            from,
            to,
            aliases,
        } => json!({
            "act": "recommend",
            "kind": kind.word(),
            "from": from,
            "to": to,
            "aliases": aliases,
        }),
        Act::Withdraw { rows } => json!({
            "act": "withdraw",
            "rows": rows
                .iter()
                .map(|row| json!({
                    "recommendation": row.recommendation,
                    "recommender": row.recommender,
                    "recipient": row.recipient,
                }))
                .collect::<Vec<Value>>(),
        }),
    };
    message["player"] = json!(press.player);
    message["at"] = json!(press.at);
    message.to_string().into_bytes()
}

// The choice whose identity is the whole title. A series is named by the
// aliases that its episodes record against.
fn whole(kind: Kind, id: &str) -> Selection {
    match kind {
        Kind::Movie => Selection::Movie { id: id.to_string() },
        Kind::Series => Selection::Episode {
            series: id.to_string(),
            season: 0,
            episode: 0,
        },
    }
}

#[cfg(test)]
mod tests;
