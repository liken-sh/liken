use std::thread::ScopedJoinHandle;
use std::time::Instant;

use volume::names::Kind;

use super::*;
use crate::catalog::Catalog;
use crate::facts::arrival;
use crate::facts::testing::Rig;

const ONE: &str = "One (2001)/One (2001).mkv";

fn rig(container: &str, needs: &str) -> Rig {
    let rig = Rig::new(Kind::Movies);
    let phases = rig.beside("phases").to_str().unwrap().to_owned();
    rig.with(CONTAINER_VARIABLE, container)
        .with(PHASE_NEEDS_VARIABLE, needs)
        .with(PHASES_VARIABLE, &phases)
}

fn board(rig: &Rig) -> Board {
    Board::new(rig.beside("phases"))
}

fn run(rig: &Rig, facts: &[FactRun]) -> Result<(), String> {
    let program = rig.program();
    let catalog = Catalog::of_the_container(&program).unwrap();
    let folders = Ok(rig.folders());
    let facts: Vec<&FactRun> = facts.iter().collect();
    Phase::of(&program)
        .unwrap()
        .run(&program, catalog, folders, &facts)
}

#[test]
fn a_phase_that_waits_for_nothing_fills_its_gap_and_ends() {
    let rig = rig("arrival", "");
    rig.write(ONE, "video");
    rig.walk();
    run(&rig, arrival::RUNS).unwrap();
    assert_eq!(board(&rig).ended("arrival").unwrap().failure, None);
    assert_eq!(rig.results("arrival"), [format!("{ONE} found")]);
    let counts = rig.column("SELECT metric || ' ' || labels || ' ' || value FROM tallies");
    assert_eq!(counts, ["attempts fact=arrival,result=found 1.0"]);
}

#[test]
fn a_phase_without_a_volume_for_the_phases_runs_its_facts_once() {
    let rig = Rig::new(Kind::Movies).with(CONTAINER_VARIABLE, "arrival");
    rig.write(ONE, "video");
    rig.walk();
    run(&rig, arrival::RUNS).unwrap();
    assert_eq!(rig.results("arrival"), [format!("{ONE} found")]);
}

#[test]
fn a_phase_says_how_many_rows_it_left_out() {
    let rig = rig("arrival", "");
    rig.write(ONE, "video");
    rig.walk();
    let latin = "INSERT INTO files (library, path, type, present) \
         VALUES ('house/films', CAST(X'46E92E6D6B76' AS TEXT), 'video', 1)";
    rig.database.connect().execute(latin, []).unwrap();
    run(&rig, arrival::RUNS).unwrap();
    assert_eq!(rig.results("arrival"), [format!("{ONE} found")]);
    assert_eq!(board(&rig).ended("arrival").unwrap().failure, None);
    let lines = rig.lines().join("\n");
    assert!(
        lines.contains("rows of the catalog, because they have names"),
        "{lines}"
    );
}

/// Waits for something that a phase does in its thread, for as long as the phase runs. False: it
/// didn't come. The limit is only for a phase that hangs, so it is far longer than a busy machine
/// needs.
fn until<T>(phase: &ScopedJoinHandle<'_, T>, came: impl Fn() -> bool) -> bool {
    let began = Instant::now();
    while !phase.is_finished() && began.elapsed() < Duration::from_secs(300) {
        if came() {
            return true;
        }
        std::thread::sleep(Duration::from_millis(5));
    }
    came()
}

#[test]
fn a_phase_works_on_rows_as_they_come() {
    let rig = rig("arrival", "identity");
    rig.write(ONE, "video");
    rig.walk();
    rig.set("UPDATE files SET present = 0");
    let mut identity = board(&rig);
    identity.start("identity").unwrap();
    std::thread::scope(|scope| {
        let phase = scope.spawn(|| run(&rig, arrival::RUNS));
        // This is one write. The clock of the phase stands still and that of a walk does not, so a
        // walk beside the phase would delete the row that the phase just wrote.
        rig.set("UPDATE files SET present = 1");
        let stamped = until(&phase, || {
            rig.results("arrival") == [format!("{ONE} found")]
        });
        let ended = board(&rig).ended("arrival").is_some();
        identity.finish("identity", Ok(())).unwrap();
        phase.join().unwrap().unwrap();
        assert!(stamped && !ended);
    });
    assert_eq!(board(&rig).ended("arrival").unwrap().failure, None);
}

#[test]
fn a_phase_does_nothing_after_a_walk_that_failed() {
    let rig = rig("arrival", "scan");
    rig.write(ONE, "video");
    rig.walk();
    let mut scan = board(&rig);
    scan.start("scan").unwrap();
    scan.finish("scan", Err("the volume left")).unwrap();
    run(&rig, arrival::RUNS).unwrap();
    assert!(rig.results("arrival").is_empty());
    assert_eq!(board(&rig).ended("arrival").unwrap().failure, None);
}

#[test]
fn a_phase_that_fails_says_so_in_its_mark() {
    let rig = rig("arrival", "");
    rig.write(ONE, "video");
    rig.walk();
    let broken = FactRun {
        fact: Fact::Arrival,
        run: |_| Err("no video has a time".to_owned()),
    };
    run(&rig, &[broken]).unwrap();
    let failure = board(&rig).ended("arrival").unwrap().failure.unwrap();
    assert_eq!(failure, "the arrival fact failed: no video has a time");
}

#[test]
fn a_phase_with_a_time_limit_ends_at_the_limit() {
    let rig = rig("trailer-files", "probe");
    let mut probe = board(&rig);
    probe.start("probe").unwrap();
    std::thread::scope(|scope| {
        let phase = scope.spawn(|| run(&rig, arrival::RUNS));
        let ended = until(&phase, || {
            rig.clock.pass(Duration::from_secs(60));
            // The wait for an event is a wait of the machine, so each step has an event.
            board(&rig).start("nfo").unwrap();
            board(&rig).ended("trailer-files").is_some()
        });
        probe.finish("probe", Ok(())).unwrap();
        phase.join().unwrap().unwrap();
        assert!(ended);
    });
    let lines = rig.lines().join("\n");
    assert!(
        lines.contains("the trailer-files phase reached its time limit of 15 minutes"),
        "{lines}"
    );
}

#[test]
fn a_phase_that_was_told_to_stop_leaves_no_mark() {
    let mut rig = rig("arrival", "scan");
    let mut scan = board(&rig);
    scan.start("scan").unwrap();
    let end = rig.end.take();
    std::thread::scope(|scope| {
        let phase = scope.spawn(|| run(&rig, arrival::RUNS));
        drop(end);
        assert!(phase.join().unwrap().is_err());
    });
    assert!(
        board(&rig)
            .ended("arrival")
            .is_none_or(|end| end.failure.is_some())
    );
    assert!(!rig.beside("phases").join("arrival.done").exists());
}

#[test]
fn a_phase_that_cannot_write_to_the_volume_of_the_phases_fails() {
    let rig = rig("arrival", "").with(PHASES_VARIABLE, "/does/not/exist");
    assert!(run(&rig, arrival::RUNS).is_err());
}

#[test]
fn the_facts_about_people_also_wait_for_the_merges() {
    let run = |fact| FactRun {
        fact,
        run: |_| Ok(()),
    };
    let (ids, credits, overview) = (
        run(Fact::ContributorIds),
        run(Fact::Credits),
        run(Fact::Overview),
    );
    assert_eq!(
        gaps_of(&[&ids, &overview]),
        [Fact::ContributorIds, Fact::Overview, Fact::ContributorMerge]
    );
    assert_eq!(gaps_of(&[&credits]), [Fact::Credits, Fact::CreditsMove]);
}
