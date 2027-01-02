//! Whom TMDb credits for a title.

use std::collections::BTreeSet;

use serde::Deserialize;
use volume::names::Kind;
use volume::{BilledPerson, Ids};

use super::{Tmdb, images::IMAGES, title_path};
use crate::providers::Failed;
use crate::providers::answer::or_default;
use crate::providers::credited::{CreditedActor, CreditedPerson, TitleCredits};

/// The most people of a cast. A title can have hundreds, and the walk reads the `.nfo` file each
/// time. People after the fiftieth are mostly extras, and the fact `appearances` would take one of
/// them for a lead whose face is like theirs.
const CAST: usize = 50;

/// The department and the job of an actor, which TMDb doesn't say.
const ACTING: (&str, &str) = ("Acting", "Actor");

#[derive(Default, Deserialize)]
#[serde(default)]
struct Credits {
    #[serde(deserialize_with = "or_default")]
    cast: Vec<Actor>,
    #[serde(deserialize_with = "or_default")]
    crew: Vec<Member>,
}

/// A movie has one character for each actor, and a series has those of all its seasons.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Actor {
    #[serde(deserialize_with = "or_default")]
    id: i64,
    #[serde(deserialize_with = "or_default")]
    name: String,
    #[serde(deserialize_with = "or_default")]
    character: String,
    #[serde(deserialize_with = "or_default")]
    order: i64,
    #[serde(deserialize_with = "or_default")]
    profile_path: String,
    #[serde(deserialize_with = "or_default")]
    roles: Vec<Role>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Role {
    #[serde(deserialize_with = "or_default")]
    character: String,
}

/// A movie has one job in each credit, and a series has those of all its seasons.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Member {
    #[serde(deserialize_with = "or_default")]
    id: i64,
    #[serde(deserialize_with = "or_default")]
    name: String,
    #[serde(deserialize_with = "or_default")]
    job: String,
    #[serde(deserialize_with = "or_default")]
    department: String,
    #[serde(deserialize_with = "or_default")]
    jobs: Vec<Job>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Job {
    #[serde(deserialize_with = "or_default")]
    job: String,
}

impl Member {
    fn jobs(&self) -> Vec<&str> {
        if self.jobs.is_empty() {
            vec![&self.job]
        } else {
            self.jobs.iter().map(|one| one.job.as_str()).collect()
        }
    }

    /// The directing department also has the assistants, so the job decides.
    fn directs(&self) -> bool {
        self.jobs().contains(&"Director")
    }

    /// Who wrote the screenplay, the story, or the novel wrote the title.
    fn writes(&self) -> bool {
        self.department == "Writing"
    }
}

impl Tmdb {
    pub fn credits(&self, kind: Kind, id: i64) -> Result<TitleCredits, Failed> {
        let list = match kind {
            Kind::Series => "aggregate_credits",
            Kind::Movies | Kind::Franchises => "credits",
        };
        let answer: Credits = self
            .requests
            .get(&format!("{}/{list}", title_path(kind, id)), &[])?;
        Ok(TitleCredits {
            cast: cast(&answer.cast),
            directors: crew(&answer.crew, Member::directs),
            writers: crew(&answer.crew, Member::writes),
            billing: billing(&answer),
        })
    }
}

fn cast(actors: &[Actor]) -> Vec<CreditedActor> {
    let credited = |actor: &Actor| CreditedActor {
        name: actor.name.trim().to_owned(),
        role: match actor.roles.first() {
            Some(role) if actor.character.is_empty() => role.character.trim().to_owned(),
            _ => actor.character.trim().to_owned(),
        },
        order: actor.order,
        thumb: picture(&actor.profile_path),
        ids: ids_of(actor.id),
    };
    let mut cast: Vec<_> = actors.iter().map(credited).collect();
    cast.sort_by_key(|actor| actor.order);
    cast.truncate(CAST);
    cast
}

fn picture(path: &str) -> String {
    if path.trim().is_empty() {
        String::new()
    } else {
        format!("{IMAGES}original{path}")
    }
}

fn ids_of(id: i64) -> Ids {
    let mut ids = Ids::default();
    if id > 0 {
        ids.insert("tmdb".to_owned(), id.to_string());
    }
    ids
}

/// The crew that `takes` takes, each person once. The id tells two people with one name apart.
fn crew(members: &[Member], takes: impl Fn(&Member) -> bool) -> Vec<CreditedPerson> {
    let mut people: Vec<CreditedPerson> = Vec::new();
    let mut held = BTreeSet::new();
    for member in members.iter().filter(|member| takes(member)) {
        let name = member.name.trim();
        let known = if member.id > 0 {
            !held.insert(member.id)
        } else {
            people
                .iter()
                .any(|person| nfo::case::equal(&person.name, name))
        };
        if name.is_empty() || known {
            continue;
        }
        people.push(CreditedPerson {
            name: name.to_owned(),
            ids: ids_of(member.id),
        });
    }
    people
}

/// Everybody, the cast in its order and then the crew. A person with two jobs has two lines.
fn billing(answer: &Credits) -> Vec<BilledPerson> {
    let (department, job) = ACTING;
    let cast = answer
        .cast
        .iter()
        .map(|actor| (actor.name.as_str(), department, job));
    let crew = answer.crew.iter().flat_map(|member| {
        member
            .jobs()
            .into_iter()
            .map(|job| (member.name.as_str(), member.department.as_str(), job))
    });
    let mut billing: Vec<BilledPerson> = Vec::new();
    for (name, department, job) in cast.chain(crew) {
        let person = BilledPerson {
            name: name.trim().to_owned(),
            department: department.trim().to_owned(),
            job: job.trim().to_owned(),
        };
        if !person.name.is_empty() && !billing.contains(&person) {
            billing.push(person);
        }
    }
    billing
}
