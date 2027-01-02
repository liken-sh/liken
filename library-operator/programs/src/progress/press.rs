//! What a press on Recommend writes, or the press that takes one back.
//!
//! The bus delivers a press at least once, and in no order: a withdraw can arrive before what it takes
//! back. So no statement depends on what came before it. `withdrawn` goes from 0 to a time and never
//! back. The row in `recommendations` is written last, and says that the store has the press. A press
//! with that row writes no pair again, so a person who was forgotten stays forgotten.

use progress::Press;
use progress::recommendation::{Act, Kind, Pair};
use sqlite_client::Row;
use sqlite_client::rusqlite::types::Value;

use crate::catalog::table::Statement;
use crate::cells;

// Ends the insert of a row that belongs to a press. Its parameter is the name of the press.
const UNLESS_RECORDED: &str = "WHERE NOT EXISTS (SELECT 1 FROM recommendations WHERE recommendation = ?) ON CONFLICT DO NOTHING";

const OF_A_PAIR: &str = "WHERE recommendation = ? AND recommender = ? AND recipient = ?";

fn key(pair: &Pair) -> Vec<Value> {
    cells![
        pair.recommendation.clone(),
        pair.recommender.clone(),
        pair.recipient.clone()
    ]
}

/// The one transaction of a press.
pub fn rows(name: &str, press: &Press) -> Vec<Statement> {
    match &press.act {
        Act::Withdraw { rows } => withdraw(rows, press.at),
        Act::Recommend { kind, aliases, .. } => {
            let mut statements: Vec<Statement> = aliases
                .iter()
                .map(|(provider, id)| {
                    Statement::new(
                        format!("INSERT INTO recommendation_aliases (recommendation, provider, id) SELECT ?, ?, ? {UNLESS_RECORDED}"),
                        cells![name.to_owned(), provider.clone(), id.clone(), name.to_owned()],
                    )
                })
                .collect();
            statements.extend(press.pairs(name).iter().map(|pair| {
                let mut params = key(pair);
                params.extend(cells![name.to_owned()]);
                Statement::new(
                    format!("INSERT INTO recommendation_people (recommendation, recommender, recipient) SELECT ?, ?, ? {UNLESS_RECORDED}"),
                    params,
                )
            }));
            statements.push(recorded(name, *kind, press, "DO NOTHING"));
            statements
        }
    }
}

fn recorded(name: &str, kind: Kind, press: &Press, held: &str) -> Statement {
    Statement::new(
        format!(
            "INSERT INTO recommendations (recommendation, kind, player, at) VALUES (?, ?, ?, ?) ON CONFLICT {held}"
        ),
        cells![
            name.to_owned(),
            kind.word().to_owned(),
            press.player.clone(),
            press.at
        ],
    )
}

// The insert is for a withdraw that arrives first. The pair is there as withdrawn then, and the press
// leaves it alone.
fn withdraw(pairs: &[Pair], at: i64) -> Vec<Statement> {
    pairs
        .iter()
        .flat_map(|pair| {
            let mut update = cells![at];
            update.extend(key(pair));
            let mut insert = key(pair);
            insert.extend(cells![at, pair.recommendation.clone()]);
            [
                Statement::new(
                    format!("UPDATE recommendation_people SET withdrawn = ? {OF_A_PAIR} AND withdrawn = 0"),
                    update,
                ),
                Statement::new(
                    format!("INSERT INTO recommendation_people (recommendation, recommender, recipient, withdrawn) SELECT ?, ?, ?, ? {UNLESS_RECORDED}"),
                    insert,
                ),
            ]
        })
        .collect()
}

/// The same rows once more, also those that are right already, because they may be damaged. `wrote`
/// says that this delivery of the press wrote its rows. Only then does a pair that is gone come back:
/// after an earlier delivery, it is gone because a person in it was forgotten.
pub fn rows_again(name: &str, press: &Press, wrote: bool) -> Vec<Statement> {
    let (kind, aliases) = match &press.act {
        Act::Withdraw { rows } => {
            let mut statements = withdraw(rows, press.at);
            statements.extend(rows.iter().map(|pair| {
                Statement::new(
                    format!("UPDATE recommendation_people SET withdrawn = withdrawn {OF_A_PAIR}"),
                    key(pair),
                )
            }));
            return statements;
        }
        Act::Recommend { .. } if !wrote => {
            let mut statements = rows(name, press);
            statements.extend(
                [
                    "UPDATE recommendation_aliases SET id = id WHERE recommendation = ?",
                    "UPDATE recommendation_people SET withdrawn = withdrawn WHERE recommendation = ?",
                    "UPDATE recommendations SET at = at WHERE recommendation = ?",
                ]
                .map(|sql| Statement::new(sql, cells![name.to_owned()])),
            );
            return statements;
        }
        Act::Recommend { kind, aliases, .. } => (*kind, aliases),
    };
    let mut statements: Vec<Statement> = aliases
        .iter()
        .map(|(provider, id)| {
            Statement::new(
                "INSERT INTO recommendation_aliases (recommendation, provider, id) VALUES (?, ?, ?)
                 ON CONFLICT DO UPDATE SET id = excluded.id",
                cells![name.to_owned(), provider.clone(), id.clone()],
            )
        })
        .collect();
    statements.extend(press.pairs(name).iter().map(|pair| {
        Statement::new(
            "INSERT INTO recommendation_people (recommendation, recommender, recipient) VALUES (?, ?, ?)
             ON CONFLICT DO UPDATE SET withdrawn = recommendation_people.withdrawn",
            key(pair),
        )
    }));
    statements.push(recorded(
        name,
        kind,
        press,
        "DO UPDATE SET kind = excluded.kind, player = excluded.player, at = excluded.at",
    ));
    statements
}

/// Whether a row is one that the press answers for.
pub fn owns(name: &str, press: &Press, row: &Row) -> bool {
    let first = row.key.first().map(String::as_str);
    match &press.act {
        Act::Withdraw { rows } => {
            row.table == "recommendation_people"
                && rows.iter().any(|pair| {
                    row.key == [&*pair.recommendation, &*pair.recommender, &*pair.recipient]
                })
        }
        Act::Recommend { .. } => {
            matches!(
                row.table.as_str(),
                "recommendations" | "recommendation_aliases" | "recommendation_people"
            ) && first == Some(name)
        }
    }
}
