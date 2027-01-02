//! What a pod does while plate-solver has a question and gives no answer.

use crate::{PlateSolver, Pod, matches, message};

/// The runtime's clock goes to the next timer whenever the test only waits.
#[tokio::test(start_paused = true)]
async fn the_catalog_waits_three_seconds_for_plate_solver() {
    let started = tokio::time::Instant::now();
    let mut pod = Pod::solver(PlateSolver::Busy).await;
    let answer = pod.ask(&message("GET /catalog HTTP/1.1", "")).await;
    assert!(answer.first.contains(" 503 "), "{answer:?}");
    let why = "plate-solver gave no answer to the question ready: it took longer than 3s\n";
    assert_eq!(answer.body, why);
    assert_eq!(started.elapsed().as_secs(), 3);
}

/// The end of the question ends the search in plate-solver, which would
/// otherwise keep the next frame waiting.
#[tokio::test]
async fn a_request_that_the_operator_gives_up_ends_its_question() {
    let mut pod = Pod::solver(PlateSolver::Busy).await;
    pod.send(&message("POST /solve HTTP/1.1", r#"{"radius": 2}"#))
        .await;
    let log = pod.close_while_busy().await;
    let want = "searched for 0 stars within 2 degrees of 0.0000, 0.0000 for TIME: the operator closed its connection";
    assert!(log.len() == 1 && matches(&log[0], want, true), "{log:?}");

    let mut pod = Pod::outbox(PlateSolver::Busy).await;
    let frame = r#"{"frame": "east-main/east-tonight/m42/M42_0001.fits"}"#;
    pod.send(&message("POST /extract HTTP/1.1", frame)).await;
    let log = pod.close_while_busy().await;
    let want = "extracting the stars of east-main/east-tonight/m42/M42_0001.fits stopped after TIME: the operator closed its connection";
    assert!(log.len() == 1 && matches(&log[0], want, true), "{log:?}");
}

/// The operator keeps its connection, and sends the next request on it.
#[tokio::test]
async fn a_connection_takes_more_than_one_request() {
    let mut pod = Pod::outbox(PlateSolver::Away).await;
    for _ in 0..2 {
        let answer = pod.ask(&message("GET /outbox HTTP/1.1", "")).await;
        assert!(answer.first.contains(" 200 "), "{answer:?}");
    }
}
