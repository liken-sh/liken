// This screen's copy of a store beside the main copy: how many rows each
// table has here and there. Both sides name their tables, and only the
// tables that both have are compared, so a browser and an operator of two
// releases still agree on the share.

use std::collections::BTreeMap;

/// The share at which a copy counts as whole. It is not every row, because
/// a walk adds rows for as long as it runs, and each one reaches a screen a
/// moment after the main copy counted it.
pub const WHOLE: f64 = 0.999;

/// How many rows each table has.
pub type Rows = BTreeMap<String, u64>;

/// The store that a copy is of. The order is the order of the metrics.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum Store {
    /// The titles, their people, and their files.
    Catalog,
    /// How far each person got, and what they recommended.
    Progress,
}

impl Store {
    /// The store's name in a metric's label and a log line.
    pub fn word(self) -> &'static str {
        match self {
            Self::Catalog => "catalog",
            Self::Progress => "progress",
        }
    }
}

/// The rows of one table, on this screen and in the main copy.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Pair {
    pub held: u64,
    pub total: u64,
}

/// One count of a copy beside the totals it was counted for.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Compared(pub BTreeMap<String, Pair>);

impl Compared {
    /// Join the rows this copy has with the totals, by table.
    pub fn new(held: &Rows, totals: &Rows) -> Self {
        Self(
            totals
                .iter()
                .filter_map(|(table, total)| {
                    let pair = Pair {
                        held: *held.get(table)?,
                        total: *total,
                    };
                    Some((table.clone(), pair))
                })
                .collect(),
        )
    }

    /// How many rows this copy lacks. Rows past a table's total, which the
    /// main copy already deleted, do not make up for rows that another
    /// table lacks.
    pub fn missing(&self) -> u64 {
        self.0
            .values()
            .map(|pair| pair.total.saturating_sub(pair.held))
            .sum()
    }

    /// The share of the main copy's rows that this copy has, from 0 to 1,
    /// or nothing where the main copy has no row to compare.
    pub fn share(&self) -> Option<f64> {
        let total: u64 = self.0.values().map(|pair| pair.total).sum();
        (total > 0).then(|| 1.0 - self.missing() as f64 / total as f64)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rows(tables: &[(&str, u64)]) -> Rows {
        tables
            .iter()
            .map(|(table, rows)| ((*table).to_string(), *rows))
            .collect()
    }

    #[test]
    fn the_share_compares_the_tables_both_sides_have() {
        // The rows held, the totals, the share, and the rows missing.
        type Case<'a> = (
            &'a str,
            &'a [(&'a str, u64)],
            &'a [(&'a str, u64)],
            Option<f64>,
            u64,
        );
        let cases: [Case<'_>; 9] = [
            ("half", &[("a", 5)], &[("a", 10)], Some(0.5), 5),
            ("whole", &[("a", 10)], &[("a", 10)], Some(1.0), 0),
            ("an empty copy", &[("a", 0)], &[("a", 10)], Some(0.0), 10),
            (
                "more rows than the total",
                &[("a", 12)],
                &[("a", 10)],
                Some(1.0),
                0,
            ),
            (
                "extra rows hide none that are missing",
                &[("a", 20), ("b", 0)],
                &[("a", 10), ("b", 10)],
                Some(0.5),
                10,
            ),
            (
                "a table only one side has",
                &[("a", 10), ("new", 1)],
                &[("a", 10), ("newer", 90)],
                Some(1.0),
                0,
            ),
            ("no table in common", &[("a", 1)], &[("b", 1)], None, 0),
            ("totals of no row", &[("a", 3)], &[("a", 0)], None, 0),
            ("totals of no table", &[("a", 3)], &[], None, 0),
        ];
        for (name, held, totals, share, missing) in cases {
            let compared = Compared::new(&rows(held), &rows(totals));
            assert_eq!(compared.share(), share, "{name}");
            assert_eq!(compared.missing(), missing, "{name}");
        }
    }
}
