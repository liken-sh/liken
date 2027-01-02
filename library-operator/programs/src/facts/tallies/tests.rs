use volume::names::Kind;

use super::*;
use crate::catalog::Catalog;
use crate::facts::testing::Rig;

fn tallies(rig: &Rig) -> Tallies {
    let program = rig.program();
    Tallies::new(
        &program,
        &Catalog::of_the_container(&program).unwrap(),
        "enrich",
        "nfo",
    )
}

fn rows(rig: &Rig) -> Vec<String> {
    rig.column("SELECT worker || ' ' || job || ' ' || container || ' ' || metric || ' ' || labels || ' ' || value FROM tallies ORDER BY metric, labels")
}

#[test]
fn the_rows_have_the_totals_since_the_start() {
    let rig = Rig::new(Kind::Movies);
    let tallies = tallies(&rig);
    tallies.attempts("identity", "found", 2);
    tallies.attempts("identity", "found", 0);
    tallies.request(&Counted {
        provider: "tmdb",
        status: "200",
        took: Duration::from_millis(1_500),
    });
    tallies.flush().unwrap();
    let want = [
        "enrich films-1 nfo attempts fact=identity,result=found 2.0",
        "enrich films-1 nfo provider_request_seconds provider=tmdb 1.5",
        "enrich films-1 nfo provider_requests provider=tmdb,status=200 1.0",
    ];
    assert_eq!(rows(&rig), want);
    tallies.attempts("identity", "found", 3);
    tallies.flush().unwrap();
    assert_eq!(
        rows(&rig)[0],
        "enrich films-1 nfo attempts fact=identity,result=found 5.0"
    );
}

#[test]
fn the_counts_are_written_at_the_end_of_the_work() {
    let rig = Rig::new(Kind::Movies);
    let tallies = tallies(&rig);
    let recording = tallies.record(&rig.log).unwrap();
    assert!(rows(&rig).is_empty());
    tallies.attempts("arrival", "error", 1);
    drop(recording);
    assert_eq!(
        rows(&rig),
        ["enrich films-1 nfo attempts fact=arrival,result=error 1.0"]
    );
}
