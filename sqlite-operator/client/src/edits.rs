//! The names of a state of a copy, of the edits of a write, and of a row.

use rusqlite::Connection;
use serde::Deserialize;

/// A state of one copy: the copy, and how many edits it had counted. It is the
/// row of the table `liken_state`. Two values of `seq` compare only when they
/// have the same `site`. The default is the state before every edit.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Cursor {
    pub site: i64,
    pub seq: i64,
}

impl Cursor {
    /// The state that the connection sees now.
    pub(crate) fn of(connection: &Connection) -> rusqlite::Result<Self> {
        connection
            .prepare_cached("SELECT site, seq FROM liken_state")?
            .query_row([], |row| {
                Ok(Self {
                    site: row.get(0)?,
                    seq: row.get(1)?,
                })
            })
    }

    /// The name of a write that changed nothing because of what a read at this
    /// cursor saw.
    pub fn unchanged(&self) -> Written {
        Written {
            site: self.site,
            from: self.seq,
            through: self.seq,
        }
    }
}

/// What one write left in the copy: the edits that the copy `site` counted past
/// `from` and up to `through`. The two are equal for a write that changed
/// nothing, and such a name stands for everything that the copy held then. The
/// default has no site, and stands for everything that the copy holds when a
/// wait for it begins.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Written {
    pub site: i64,
    pub from: i64,
    pub through: i64,
}

impl Written {
    pub fn changed(&self) -> bool {
        self.through > self.from
    }

    /// The name of everything that the copy held at the end of this write.
    pub fn unchanged(&self) -> Self {
        Self {
            from: self.through,
            ..*self
        }
    }

    /// Joins the write that followed this one, so several transactions have one
    /// name. It also covers what others wrote into the same copy in between,
    /// which only makes a wait longer. It keeps the first copy, so a wait says
    /// so when the copy became another one in between.
    pub fn and(&self, next: Self) -> Self {
        if *self == Self::default() {
            return next;
        }
        let through = self.through.max(next.through);
        let from = if self.changed() {
            self.from
        } else if next.changed() {
            next.from
        } else {
            through
        };
        Self {
            site: self.site,
            from,
            through,
        }
    }
}

/// One row, by its table and its primary key. The key has the values in their
/// order, each as a text, and a blob in hexadecimal.
#[derive(Clone, Debug, PartialEq, Eq, Deserialize)]
pub struct Row {
    pub table: String,
    pub key: Vec<String>,
}

#[cfg(test)]
mod tests {
    use super::*;

    fn written(from: i64, through: i64) -> Written {
        Written {
            site: 7,
            from,
            through,
        }
    }

    #[test]
    fn several_writes_have_one_name() {
        let cases = [
            (
                "two that changed rows",
                written(1, 3),
                written(5, 6),
                written(1, 6),
            ),
            (
                "one that changed nothing first",
                written(3, 3),
                written(5, 6),
                written(5, 6),
            ),
            (
                "one that changed nothing last",
                written(1, 3),
                written(6, 6),
                written(1, 6),
            ),
            (
                "two that changed nothing",
                written(3, 3),
                written(6, 6),
                written(6, 6),
            ),
            (
                "nothing before",
                Written::default(),
                written(5, 6),
                written(5, 6),
            ),
            (
                "another copy last",
                written(1, 3),
                Written {
                    site: 8,
                    from: 0,
                    through: 2,
                },
                written(1, 3),
            ),
        ];
        for (name, first, last, joined) in cases {
            assert_eq!(first.and(last), joined, "{name}");
        }
    }

    #[test]
    fn a_write_that_changed_nothing_stands_for_what_the_copy_held() {
        assert_eq!(written(1, 3).unchanged(), written(3, 3));
        assert_eq!(Cursor { site: 7, seq: 3 }.unchanged(), written(3, 3));
        assert!(written(1, 3).changed() && !written(3, 3).changed());
    }
}
