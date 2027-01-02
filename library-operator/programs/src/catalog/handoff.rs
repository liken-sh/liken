//! The last thing that a Job does. Its rows are only on its own node at first, and the node can be
//! lost. So the Job waits until they are safe on other nodes, and then writes that its run finished.

use std::time::Duration;

use sqlite_client::{Ended, Error, Written};

use super::runs::RunRow;
use super::table::Stored;
use super::{Catalog, spoken};
use crate::log::Log;

/// Waits until everything that this copy has is safe on other nodes, writes the finished run, and
/// waits for that too. So a finished run says that the rows of its Job are safe.
pub fn hand_off(
    catalog: &Catalog,
    library: &str,
    run: &RunRow,
    log: &Log,
    within: Duration,
) -> Result<(), String> {
    catalog.log_left_out(log);
    let until = catalog.stop().within(within);
    let safe = |written: Written| {
        let own = |row: &sqlite_client::Row| row.key.first().is_some_and(|held| held == library);
        match catalog.store().wait_durable(&written, &own, &until) {
            Err(error) if can_go_on(&error) => {
                log.line(&format!(
                    "after the {} run of {}: {error}",
                    run.worker, run.job
                ));
                Ok(())
            }
            Err(error) if error.ended() == Some(Ended::Deadline) => Err(format!(
                "the rows of the {} run of {} are not safe on other nodes after {}: {error}",
                run.worker,
                run.job,
                spoken(within)
            )),
            other => other.map_err(|error| error.to_string()),
        }
    };
    safe(Written::default())?;
    // In another copy, that wait said nothing of the rows that the Job wrote into the first one.
    catalog.same_copy()?;
    let written = catalog
        .write(vec![run.row(library)])
        .map_err(|error| format!("could not write the finished run of {library}: {error}"))?;
    safe(written)
}

/// Whether all rows are safe and some were damaged or lost to another node. The next walk writes
/// those again. In a copy that became another one, nobody knows which rows of the Job it has, so the
/// Job fails.
fn can_go_on(error: &Error) -> bool {
    error
        .write_again()
        .is_some_and(|again| !again.another_copy())
}
