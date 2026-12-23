// The pool: every candidate strip the day may draw, as the query that
// reads it, the name a heading draws, and the weight the draw favors it
// by. A genre weighs the titles that carry it, with the ones that lead
// with it counted twice. A person weighs their works. A set weighs its
// members. A list weighs what [`lists`] gives it, and not its films, because
// the longest list would win most days.

use super::draw::Date;
use super::recency::FLOOR;
use super::reception::Side;
use super::{Query, Source};

/// The kinds a candidate can be, so the draw takes no two of one kind
/// until every kind has been drawn once. A `List` is a query the catalog
/// makes out of what it knows of its films, such as the anniversaries.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
pub enum Kind {
    Genre,
    Person,
    Set,
    List,
}

impl Kind {
    /// Whether a day may draw a second strip of this kind, once it has
    /// drawn one of each. A day draws one list at most, so the films the
    /// viewers liked more and the films the critics did never share a
    /// page.
    pub fn repeats(self) -> bool {
        match self {
            Self::Genre | Self::Person | Self::Set => true,
            Self::List => false,
        }
    }
}

/// Every list this day may draw, with its weight against the others. The
/// anniversaries weigh as much as the two disputes together, because they
/// change from day to day and the disputes hardly do.
fn lists(today: Date) -> [(Query, u64); 3] {
    let disputed = |side| Query::Disputed { side };
    [
        (Query::Anniversaries { today }, 2),
        (disputed(Side::Viewers), 1),
        (disputed(Side::Critics), 1),
    ]
}

/// The lists of this day that answer enough films for a strip, as every
/// source adds them to its pool. A list with too few is no candidate, or
/// the day could draw a strip that shows nothing.
pub fn listed(source: &mut dyn Source, today: Date) -> Vec<Candidate> {
    lists(today)
        .into_iter()
        .filter(|(query, _)| source.wall(query).slots.len() >= FLOOR)
        .map(|(query, weight)| Candidate {
            name: query.name(""),
            query,
            weight,
        })
        .collect()
}

/// One candidate of the pool: the query, the name its strip is headed
/// by, and its weight.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Candidate {
    pub query: Query,
    pub name: String,
    pub weight: u64,
}

impl Candidate {
    /// What the draw knows the candidate by, the same on every day and every
    /// screen. Two people or two sets can share a name, and a genre and a
    /// subgenre can too, so it is the id and not the name.
    pub fn key(&self) -> String {
        match &self.query {
            Query::Genre { name, .. } => format!("genre {name}"),
            Query::Subgenre { theme, .. } => format!("subgenre {}", theme.slug),
            Query::Person { library, path } => format!("person {library} {path}"),
            Query::Set { library, id } => format!("set {library} {id}"),
            _ => format!("list {}", self.name),
        }
    }

    /// The candidate's kind. It comes off the query because only a few
    /// query shapes enter the pool, and the shape says which.
    pub fn kind(&self) -> Kind {
        match self.query {
            Query::Person { .. } => Kind::Person,
            Query::Set { .. } => Kind::Set,
            Query::Anniversaries { .. } | Query::Disputed { .. } => Kind::List,
            // A subgenre stands where a genre does, so both are one kind.
            _ => Kind::Genre,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::{GenreSort, Order};

    #[test]
    fn a_candidates_kind_is_its_querys_shape() {
        let genre = Candidate {
            query: Query::Genre {
                name: "Western".into(),
                order: Order::Released,
                sort: GenreSort::default(),
            },
            name: "Western".into(),
            weight: 5,
        };
        assert_eq!(genre.kind(), Kind::Genre);
        let person = Candidate {
            query: Query::Person {
                library: "screening/features".into(),
                path: ".contributors/A Player".into(),
            },
            name: "A Player".into(),
            weight: 4,
        };
        assert_eq!(person.kind(), Kind::Person);
        let set = Candidate {
            query: Query::Set {
                library: "screening/features".into(),
                id: "set:1".into(),
            },
            name: "The Cycle".into(),
            weight: 3,
        };
        assert_eq!(set.kind(), Kind::Set);
        let today = Date {
            year: 2026,
            month: 9,
            day: 3,
        };
        for (query, weight) in lists(today) {
            let list = Candidate {
                name: query.name(""),
                query,
                weight,
            };
            assert_eq!(list.kind(), Kind::List, "{}", list.name);
        }
    }
}
