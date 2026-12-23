// The in-memory index that answers the `Search` query. Corrosion's
// schema allows only tables and indexes, so no FTS5 table replicates,
// and a second database file next to the replica would be one more
// thing to be stale or torn on a one-gigabyte machine. The catalog is
// thousands of titles, so a folded copy of every searchable string fits
// in a few megabytes and a read over all of it takes milliseconds.
//
// The index is built whole from the replica and replaced whole. A
// partial update would be a second copy of the catalog's state with its
// own bugs, and a whole build is cheap enough to run after every quiet
// period on the updates feed.

use std::mem::size_of;

use crate::catalog::Slot;

// The build: items and people go in one at a time, and `finish` lays
// them out as the flat arrays a read walks.
mod build;

// The fold: what every string and every query text is reduced to
// before they are compared.
pub(super) mod fold;

// The names: how a whole title meets the whole text.
mod named;

// The rank: where a match landed and how it matched, as the byte a read
// orders hits by.
mod rank;

use named::{Asked, Named};

pub use build::{Builder, Item, Person, Place};
pub use rank::{Kind, Where};

/// The kind word a person's slot carries. The wall reads it to open the
/// person's page instead of a title's.
pub const PEOPLE: &str = "people";

/// The file name of a person's headshot under their path. The index
/// holds a flag and derives the art path at the read, because holding
/// the path for every person cost about 5 MB at the scale test's size.
pub const HEADSHOT: &str = "headshot.jpg";

/// One string in the text arena: its byte offset and its length. Every
/// string the index holds is a span, so a title costs eight bytes plus
/// its text and no allocation of its own.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
struct Span {
    at: u32,
    len: u32,
}

// One title the index answers with: enough of a `Slot` to draw its
// card. The library and the kind word repeat across thousands of rows,
// so each is an index into a short list and costs two bytes.
#[derive(Debug, Clone, Copy)]
struct Held {
    id: Span,
    title: Span,
    released: Span,
    art: Span,
    rating: Span,
    tagline: Span,
    sort_key: Span,
    duration: i32,
    seasons: i32,
    // Where the item's alternate titles start in the index's list of
    // them, and how many it holds, so a hit that matched one can name it.
    alternates: u32,
    alternate_count: u8,
    library: u16,
    word: u16,
    kind: Kind,
}

// One person the index answers with. A person has no release, runtime,
// or rating, so a `Held` for each of 33,000 contributors would waste
// most of its bytes. People are a second list after the titles, and one
// numbering runs over both.
#[derive(Debug, Clone, Copy)]
struct Someone {
    path: Span,
    name: Span,
    library: u16,
    headshot: bool,
}

// One text of an item: the strings a search reads together. An item's own
// text is its names and its plot, and each episode of a series is a text
// more, with its numbers and its title, which name it on the card.
#[derive(Debug, Clone, Copy, Default)]
struct Text {
    item: u32,
    season: u16,
    episode: u16,
    title: Span,
}

/// How large the index is. `entries` counts the strings folded in,
/// `items` the titles and people, `words` the vocabulary, and `bytes`
/// the memory the arrays hold. The stats line reports it.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Size {
    pub entries: usize,
    pub items: usize,
    pub words: usize,
    pub bytes: usize,
}

/// The index. Every string is a span into one text arena, and every
/// link from a word to a text is one `u32`, the text's number over the rank
/// of the word in it. Flat arrays keep the index at a few bytes per link
/// and let a read walk them with no pointer chasing.
#[derive(Debug, Default)]
pub struct Index {
    text: String,
    words: Vec<Span>,
    // The offset where each word's links start in `links`. It has one entry more than `words`, so the links of word `n` are
    // always `firsts[n]..firsts[n + 1]`.
    firsts: Vec<u32>,
    links: Vec<u32>,
    texts: Vec<Text>,
    items: Vec<Held>,
    // Every title's alternate titles, each title's together in one run.
    alternates: Vec<Span>,
    people: Vec<Someone>,
    libraries: Vec<String>,
    kinds: Vec<String>,
    folded: usize,
}

impl Index {
    /// The ranked hits for this text. Every word of it must match the same
    /// item, so "gullwing 1989" narrows instead of widening, and within the
    /// item one text and the item's names: a long series says most words
    /// somewhere, so words out of several episodes are no match. Text that
    /// folds to no words answers nothing.
    pub fn find(&self, text: &str) -> Vec<Slot> {
        let asked = fold::asked(text);
        if asked.is_empty() {
            return Vec::new();
        }
        let mut found = Found::new(self.count(), self.texts.len());
        // An article that starts the text finds nothing on its own, because
        // people add one to a title that has none. The order of the hits
        // takes it into account.
        let article = usize::from(named::leading(&asked.join(" ")).is_some());
        for (word, spelled) in asked.iter().zip(fold::spelled(text)).skip(article) {
            self.walk(word, &mut found);
            let whole = found.close(&self.texts);
            let parts = fold::parts(&spelled);
            let apart = parts.iter().map(|part| {
                self.walk(part, &mut found);
                found.close(&self.texts)
            });
            // A word with an apostrophe in it is met whole, or by every one
            // of its parts.
            let apart = apart.reduce(|one, other| paired(&one, &other, u16::max));
            found.take(&match apart {
                Some(apart) => paired(&whole, &apart, u16::min),
                None => whole,
            });
        }
        found.settle(&self.texts);
        let typed = Asked::new(text);
        let mut hits: Vec<Hit> = (0..self.count())
            .filter(|item| found.best[*item] != NOWHERE)
            .map(|item| self.hit(&typed, &found, item))
            .collect();
        hits.sort_by(|one, other| self.order(&found, one, other));
        hits.into_iter()
            .map(|Hit { item, named, .. }| {
                let mut slot = self.slot(item);
                // A title the text names is a match on the name, though an
                // article of the text is in the plot alone.
                if named != Named::Part {
                    return slot;
                }
                let rank = found.rank(item);
                slot.aside = rank::aside(rank);
                if rank::on_alternate(rank) {
                    slot.matched = self.matched(item, &asked);
                } else if found.on_episode(item) {
                    slot.matched = self.episode(found.text[item] as usize);
                }
                slot
            })
            .collect()
    }

    // The alternate title a hit matched, which its card shows because the
    // title it shows does not say why the hit is there. The query's words
    // can land on two alternates, so the one that meets the most of them
    // names the hit, and the first of equals in the order the item holds
    // them.
    fn matched(&self, item: usize, asked: &[String]) -> String {
        let Some(held) = self.items.get(item) else {
            return String::new();
        };
        let start = held.alternates as usize;
        let spans = &self.alternates[start..start + held.alternate_count as usize];
        let mut best = (0, Span::default());
        for span in spans {
            let words = fold::words(self.slice(*span));
            let met = asked
                .iter()
                .filter(|asked| words.iter().any(|word| rank::relate(word, asked).is_some()))
                .count();
            if met > best.0 {
                best = (met, *span);
            }
        }
        self.slice(best.1).to_string()
    }

    // The episode a hit matched, for the second line of its card, because
    // the card shows the series.
    fn episode(&self, text: usize) -> String {
        let text = &self.texts[text];
        let numbers = format!("S{:02} · E{:02}", text.season, text.episode);
        match self.slice(text.title) {
            "" => numbers,
            title => format!("{numbers} · {title}"),
        }
    }

    /// The size of the index, counted from the arrays' capacities.
    pub fn size(&self) -> Size {
        Size {
            entries: self.folded,
            items: self.count(),
            words: self.words.len(),
            bytes: self.text.capacity()
                + self.words.capacity() * size_of::<Span>()
                + self.firsts.capacity() * size_of::<u32>()
                + self.links.capacity() * size_of::<u32>()
                + self.texts.capacity() * size_of::<Text>()
                + self.items.capacity() * size_of::<Held>()
                + self.alternates.capacity() * size_of::<Span>()
                + self.people.capacity() * size_of::<Someone>()
                + self
                    .libraries
                    .iter()
                    .chain(&self.kinds)
                    .map(|name| name.capacity() + size_of::<String>())
                    .sum::<usize>(),
        }
    }

    // Fold every match of one query word into the tally. The scan is
    // over the whole vocabulary because the inside-a-word rung has no
    // order that groups its matches. At 80,000 words the scan takes
    // about 10 ms in a debug build.
    fn walk(&self, asked: &str, found: &mut Found) {
        for (word, span) in self.words.iter().enumerate() {
            let Some(relation) = rank::relate(self.slice(*span), asked) else {
                continue;
            };
            let links = self.firsts[word] as usize..self.firsts[word + 1] as usize;
            for link in links {
                let (text, stored) = rank::unpacked(self.links[link]);
                let item = self.texts[text].item as usize;
                found.mark(item, text, rank::found(stored, relation), stored);
            }
        }
    }

    // How the name of one item meets the whole text. A person's name is
    // ranked by its words alone, because a person has no sequels.
    fn hit(&self, typed: &Asked, found: &Found, item: usize) -> Hit {
        let (named, name) = match self.items.get(item) {
            Some(held) => {
                let title = self.slice(held.title);
                (typed.names(title), title)
            }
            None => (
                Named::Part,
                self.slice(self.people[item - self.items.len()].name),
            ),
        };
        Hit {
            item,
            named,
            article: named != Named::Part && typed.adds_article(name),
            folds: rank::on_own_name(found.rank(item)) && typed.folds(name),
        }
    }

    // The order two hits stand in: how much of the title the text is, then
    // a title with the article that was typed, then the rank, then a name
    // spelled as typed over one that only folds to it, then the kind, then
    // the newest release, then the sort key.
    fn order(&self, found: &Found, one: &Hit, other: &Hit) -> std::cmp::Ordering {
        let names = |hit: &Hit| (hit.named, hit.article, found.rank(hit.item), hit.folds);
        let by_name = names(one).cmp(&names(other));
        let (one, other) = (one.item, other.item);
        by_name
            .then_with(|| self.ties(found, one).cmp(&self.ties(found, other)))
            .then_with(|| self.released(other).cmp(self.released(one)))
            .then_with(|| self.sort_key(one).cmp(self.sort_key(other)))
    }

    // The kind a hit ties by. An episode's strings are folded onto its
    // series, so the hit answers as the series. When the deciding match
    // came off an episode's string, the hit ties as an episode, which
    // keeps the plan's order of series before episodes.
    fn ties(&self, found: &Found, item: usize) -> Kind {
        if found.on_episode(item) {
            return Kind::Episode;
        }
        match self.items.get(item) {
            Some(held) => held.kind,
            None => Kind::Person,
        }
    }

    // Titles and people share one numbering: a person's number is their
    // position in `people` plus the count of titles.
    fn count(&self) -> usize {
        self.items.len() + self.people.len()
    }

    fn released(&self, item: usize) -> &str {
        match self.items.get(item) {
            Some(held) => self.slice(held.released),
            None => "",
        }
    }

    fn sort_key(&self, item: usize) -> &str {
        match self.items.get(item) {
            Some(held) => self.slice(held.sort_key),
            None => self.slice(self.people[item - self.items.len()].name),
        }
    }

    fn slice(&self, span: Span) -> &str {
        &self.text[span.at as usize..(span.at + span.len) as usize]
    }

    // One title as the slot a wall draws.
    fn slot(&self, item: usize) -> Slot {
        let Some(held) = self.items.get(item) else {
            return self.someone(item - self.items.len());
        };
        Slot {
            library: self.libraries[held.library as usize].clone(),
            kind: self.kinds[held.word as usize].clone(),
            id: self.slice(held.id).to_string(),
            title: self.slice(held.title).to_string(),
            released: self.slice(held.released).to_string(),
            art: self.slice(held.art).to_string(),
            duration: held.duration as i64,
            rating: self.slice(held.rating).to_string(),
            score: None,
            tagline: self.slice(held.tagline).to_string(),
            parts: String::new(),
            episode: None,
            new: 0,
            seasons: held.seasons as i64,
            progress: None,
            matched: String::new(),
            remembers: None,
            scores: None,
            aside: false,
            said: None,
            recommenders: Vec::new(),
        }
    }

    // One person as the slot their page opens from. The id is the path
    // the person's page reads by.
    fn someone(&self, at: usize) -> Slot {
        let someone = self.people[at];
        let path = self.slice(someone.path);
        Slot {
            library: self.libraries[someone.library as usize].clone(),
            kind: PEOPLE.to_string(),
            art: match someone.headshot {
                true => format!("{path}/{HEADSHOT}"),
                false => String::new(),
            },
            id: path.to_string(),
            title: self.slice(someone.name).to_string(),
            ..Slot::default()
        }
    }
}

// One item that a text found, with how its name meets that text.
struct Hit {
    item: usize,
    named: Named,
    // Whether the text names the title but starts with an article that the
    // title does not have.
    article: bool,
    folds: bool,
}

// The tally one read builds over every text. A text's rank is the weakest
// of the ranks its query words reached. With the best instead, "serial 03"
// would rank "Serial 12" (whose episode is titled "Segment 03") level with
// "Serial 03", because both match "serial" on the title.
//
// A rank here is the rank a read compares, over one bit for a match on an
// episode's string. The bit ranks an equal match on an item's own string
// first, and it decides the kind a tie breaks by.
struct Found {
    // The weakest word of each text so far.
    texts: Vec<u16>,
    // The best match of the word in hand, for each item's names and for
    // each text's other strings.
    names: Vec<u16>,
    words: Vec<u16>,
    // The best text of each item and its rank, once every word is in.
    best: Vec<u16>,
    text: Vec<u32>,
}

// Two sets of ranks as one, text by text.
fn paired(one: &[u16], other: &[u16], of: fn(u16, u16) -> u16) -> Vec<u16> {
    one.iter()
        .zip(other)
        .map(|(one, other)| of(*one, *other))
        .collect()
}

// The rank of a word that is not there, which is weaker than every other.
const NOWHERE: u16 = u16::MAX;

impl Found {
    fn new(items: usize, texts: usize) -> Self {
        Self {
            texts: vec![0; texts],
            names: vec![NOWHERE; items],
            words: vec![NOWHERE; texts],
            best: vec![NOWHERE; items],
            text: vec![0; items],
        }
    }

    // One match of one query word. A word counts at its best match however
    // many strings it lands in, so an item with a long plot does not
    // out-hit an item whose title is the word.
    fn mark(&mut self, item: usize, text: usize, rank: u8, stored: u8) {
        let rank = u16::from(rank) << 1 | u16::from(rank::from_episode(stored));
        let best = match rank::on_name(stored) {
            true => &mut self.names[item],
            false => &mut self.words[text],
        };
        *best = rank.min(*best);
    }

    // The rank of the word just finished in every text. The names of an item
    // count with each of its texts, so "the serial, the coppice" finds the
    // episode.
    fn close(&mut self, texts: &[Text]) -> Vec<u16> {
        let ranks = texts
            .iter()
            .zip(&self.words)
            .map(|(text, word)| *word.min(&self.names[text.item as usize]))
            .collect();
        self.names.fill(NOWHERE);
        self.words.fill(NOWHERE);
        ranks
    }

    // Fold the ranks of one query word into every text's own. A word that is
    // nowhere in a text leaves the text out for good.
    fn take(&mut self, word: &[u16]) {
        for (text, word) in self.texts.iter_mut().zip(word) {
            *text = (*text).max(*word);
        }
    }

    // Take each item's best text. The first of equals is the item's own.
    fn settle(&mut self, texts: &[Text]) {
        for (at, text) in texts.iter().enumerate() {
            let item = text.item as usize;
            if self.texts[at] < self.best[item] {
                self.best[item] = self.texts[at];
                self.text[item] = at as u32;
            }
        }
    }

    fn rank(&self, item: usize) -> u8 {
        (self.best[item] >> 1) as u8
    }

    fn on_episode(&self, item: usize) -> bool {
        self.best[item] & 1 == 1
    }
}

#[cfg(test)]
mod tests;
