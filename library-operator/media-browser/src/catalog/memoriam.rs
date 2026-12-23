// The people who died lately, and the strips that show their work: which
// day a person's time on the home page ends, which of their titles stand for
// them, and which people have a strip of their own.

use std::cmp::Reverse;
use std::collections::HashSet;

use super::draw::Date;
use super::pool::Candidate;
use super::recency::{FLOOR, date_seconds};
use super::{Query, Slot};

/// How many days after a death, or after the day it was found, a person is
/// shown.
pub const DAYS: i64 = 7;

/// How many days after a death it can be found and still count from the day
/// it was found. An old death that a scan reads for the first time today is
/// no news.
pub const FOUND_WITHIN: i64 = 30;

const DAY: i64 = 86_400;

/// How many titles one person has in the shared strip, so that nobody's work
/// hides somebody else's.
const TITLES: usize = 3;

/// How many people have a strip of their own on one day.
const OWN: usize = 2;

/// The last day a person is shown, in seconds, or nothing where the date of
/// death is no whole day. `found` is empty where nobody recorded the day.
pub fn until(died: &str, found: &str) -> Option<i64> {
    let died = date_seconds(died)?;
    let found = date_seconds(found).filter(|found| *found <= died + FOUND_WITHIN * DAY);
    Some(found.unwrap_or(died).max(died) + DAYS * DAY)
}

/// The first date of death a person shown today can have.
pub fn since(today: Date) -> Date {
    Date::from_seconds(today.seconds() - (FOUND_WITHIN + DAYS) * DAY)
}

/// The years of a life as a card and a heading say them: `1930–2026`, or
/// `died 2026` where no year of birth is known.
pub fn years(born: &str, died: &str) -> String {
    let year = |date: &str| date.split('-').next().unwrap_or_default().to_string();
    match (year(born), year(died)) {
        (born, died) if born.is_empty() => format!("died {died}"),
        (born, died) => format!("{born}\u{2013}{died}"),
    }
}

/// The person that a card of the shared strip stands for.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Life {
    pub name: String,
    /// The years of the life, as `years` words them.
    pub years: String,
}

/// One person who is shown today, with their work across every library.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Mourned {
    /// Each library and directory that holds the person. The first one is
    /// the entry their own strip opens.
    pub entries: Vec<(String, String)>,
    pub name: String,
    pub born: String,
    pub died: String,
    /// The titles they directed or led, newest first, each once.
    pub led: Vec<Slot>,
    /// The titles they had a smaller part in, newest first, each once.
    pub small: Vec<Slot>,
}

impl Mourned {
    // What stands for the person: the titles they led, or their smaller parts
    // where they led none.
    fn titles(&self) -> &[Slot] {
        match self.led.is_empty() {
            true => &self.small,
            false => &self.led,
        }
    }

    // What each of their cards in the shared strip says.
    fn life(&self) -> Life {
        Life {
            name: self.name.clone(),
            years: years(&self.born, &self.died),
        }
    }
}

/// What the home page shows of the people who died lately.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Memorial {
    /// The people with a strip of their own, the most recent death first.
    pub own: Vec<Mourned>,
    /// The cards of the strip that everybody else shares.
    pub shared: Vec<Slot>,
}

impl Memorial {
    /// Share the strips out. The most recent deaths come first, and people
    /// who died on one day are in the order of their names.
    pub fn of(mut people: Vec<Mourned>) -> Self {
        people.retain(|person| !person.titles().is_empty());
        people.sort_by(|one, other| {
            (Reverse(&one.died), &one.name).cmp(&(Reverse(&other.died), &other.name))
        });
        let mut own = Vec::new();
        let mut sharing = Vec::new();
        for person in people {
            match person.led.len() >= FLOOR && own.len() < OWN {
                true => own.push(person),
                false => sharing.push(person),
            }
        }
        Self {
            own,
            shared: shared(&sharing),
        }
    }

    /// The strips of the page, the shared one first.
    pub fn strips(&self, today: Date) -> Vec<Query> {
        let shared = (!self.shared.is_empty()).then_some(Query::InMemoriam { today });
        let own = self.own.iter().filter_map(|person| {
            let (library, path) = person.entries.first()?.clone();
            Some(Query::Remembered { library, path })
        });
        shared.into_iter().chain(own).collect()
    }

    /// Whether the day's draw may still take this candidate. A person with a
    /// strip of their own needs no second one, under any library's entry.
    pub fn leaves(&self, candidate: &Candidate) -> bool {
        let Query::Person { library, path } = &candidate.query else {
            return true;
        };
        let theirs = |entry: &(String, String)| (&entry.0, &entry.1) == (library, path);
        !self
            .own
            .iter()
            .any(|person| person.entries.iter().any(theirs))
    }
}

// Each person's titles in turn. A title that two people share is one card,
// for the more recent death, and the other person's next title takes its
// place. A person with no other title keeps the one they share, because
// nobody is left out.
fn shared(people: &[Mourned]) -> Vec<Slot> {
    let mut taken: HashSet<&str> = HashSet::new();
    let mut cards = Vec::new();
    for person in people {
        let mut picks: Vec<&Slot> = person
            .titles()
            .iter()
            .filter(|title| !taken.contains(title.id.as_str()))
            .take(TITLES)
            .collect();
        if picks.is_empty() {
            picks.extend(person.titles().first());
        }
        for title in picks {
            taken.insert(&title.id);
            cards.push(Slot {
                remembers: Some(person.life()),
                ..title.clone()
            });
        }
    }
    cards
}

#[cfg(test)]
mod tests;
