//! The mode `cleanup`: deletes every row of a Library that somebody deleted. The operator lets the
//! Library go once the Job succeeds.

use sqlite_client::{Error, Row, Written};

use crate::Program;
use crate::catalog::runs::RUNS;
use crate::catalog::table::Statement;
use crate::catalog::{Catalog, HANDOFF_VARIABLE, LONGEST_WAIT, SYNC_VARIABLE};
use crate::cells;
use crate::log::Log;
use crate::modes::Mode;

pub const MODE: Mode = Mode {
    name: "cleanup",
    does: "Deletes the rows of a Library that is gone.",
    run,
};

fn run(program: &Program) -> Result<(), String> {
    clean(program).map_err(|error| format!("the cleanup job failed: {error}"))
}

fn clean(program: &Program) -> Result<(), String> {
    let environment = &program.environment;
    let library = format!(
        "{}/{}",
        environment.text("LIBRARY_NAMESPACE"),
        environment.text("LIBRARY_NAME")
    );
    let catalog = Catalog::of_the_container(program)?;
    program
        .log
        .line(&format!("sweeping {library} out of the catalog"));
    // A row that another node wrote and this one does not have yet would stay.
    catalog.catch_up(environment.duration(SYNC_VARIABLE, LONGEST_WAIT))?;
    sweep(&catalog, &library, &program.log)?;

    let until = catalog
        .stop()
        .within(environment.duration(HANDOFF_VARIABLE, LONGEST_WAIT));
    let own = |row: &Row| row.key.first().is_some_and(|held| *held == library);
    // A delete can lose to an older write of another node. The row is there again then, so a second
    // sweep finds it.
    let again = |_: &[Row]| {
        sweep(&catalog, &library, &program.log)
            .map(|()| Written::default())
            .map_err(Error::other)
    };
    catalog
        .store()
        .until_durable(&Written::default(), &own, again, &until)
        .map_err(|error| {
            format!("the deletes of {library} are not safe on other nodes: {error}")
        })?;
    catalog.same_copy()
}

fn sweep(catalog: &Catalog, library: &str, log: &Log) -> Result<(), String> {
    let of_it = cells![library.to_owned()];
    let removed = catalog
        .sweep_library(library)
        .map_err(|error| format!("could not sweep {library}: {error}"))?;
    // The runs go last. They are not among the rows that a walk writes, so no sweep has them.
    let runs = format!("FROM {} WHERE library = ?1", RUNS.name);
    let count = catalog
        .count(&format!("SELECT count(*) {runs}"), &of_it)
        .and_then(|count| {
            let delete = Statement::new(format!("DELETE {runs}"), of_it);
            catalog.apply(&[delete]).map(|_| count)
        })
        .map_err(|error| format!("could not sweep the runs of {library}: {error}"))?;
    let removed = removed + usize::try_from(count).unwrap_or_default();
    log.line(&format!("swept {library}: {removed} rows removed"));
    Ok(())
}

#[cfg(test)]
mod tests;
