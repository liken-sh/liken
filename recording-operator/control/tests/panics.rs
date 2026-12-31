//! A fault in any task of a program ends the process. The kubelet starts the container again,
//! while a control that goes on without its keyboard, or with a press that never ends, looks
//! healthy.

use std::env;
use std::process::{Command, Output};
use std::sync::Arc;
use std::time::Duration;

use studio_control::control::{Connections, Served, run};
use studio_control::fake_api::FakeApi;
use studio_control::feeds::http::Client;
use studio_control::now::Clock;
use studio_control::panics;
use studio_control::requests::Underway;
use studio_control::time::Time;
use tokio::time::sleep;

const CHILD: &str = "TEST_THAT_MAY_END";

/// Runs a test in a process of its own, which can end. There it returns `None`.
fn in_a_process(test: &str) -> Option<Output> {
    if env::var_os(CHILD).is_some() {
        panics::end_the_process();
        return None;
    }
    let mut child = Command::new(env::current_exe().unwrap());
    child
        .args(["--exact", test, "--nocapture"])
        .env(CHILD, "yes");
    Some(child.output().unwrap())
}

fn has_ended(output: &Output) {
    let said = String::from_utf8_lossy(&output.stderr);
    assert_eq!(output.status.code(), Some(101), "{said}");
    assert!(said.contains("on purpose"), "{said}");
}

/// Returns the connections of a control whose cluster has none of its kinds.
fn connections() -> Connections {
    let nobody = || std::io::Error::from(std::io::ErrorKind::ConnectionRefused);
    Connections {
        cluster: FakeApi::new().cluster(),
        programs: Client::new(Arc::new(move |_| Box::pin(async move { Err(nobody()) }))),
        mixers: Arc::new(move |_| Box::pin(async move { Err(nobody()) })),
        keyboard: Arc::new(|| Box::pin(async { vec![] })),
        clock: Clock::at(Time::from_nanoseconds(1_797_898_502_000_000_000)),
        log: Arc::new(|_| {}),
    }
}

async fn runs(with: Connections) {
    let served = Arc::new(Served::new(with.programs.clone()));
    let end = sleep(Duration::from_secs(600));
    run(with, ("music", "practice"), served, end).await;
}

#[tokio::test(start_paused = true)]
async fn a_control_that_goes_on_has_no_fault() {
    runs(connections()).await;
}

#[tokio::test(start_paused = true)]
async fn a_fault_in_the_reader_of_the_keyboard() {
    if let Some(output) = in_a_process("a_fault_in_the_reader_of_the_keyboard") {
        return has_ended(&output);
    }
    runs(Connections {
        keyboard: Arc::new(|| Box::pin(async { panic!("on purpose") })),
        ..connections()
    })
    .await;
}

#[tokio::test(start_paused = true)]
async fn a_fault_in_a_watch() {
    if let Some(output) = in_a_process("a_fault_in_a_watch") {
        return has_ended(&output);
    }
    runs(Connections {
        // The watches of the missing kinds write the first lines.
        log: Arc::new(|line| panic!("on purpose: {line}")),
        ..connections()
    })
    .await;
}

#[tokio::test(start_paused = true)]
async fn a_fault_in_the_requests_of_a_press() {
    if let Some(output) = in_a_process("a_fault_in_the_requests_of_a_press") {
        return has_ended(&output);
    }
    let underway = Underway::default();
    underway.spawn(async { panic!("on purpose") });
    sleep(Duration::from_secs(600)).await;
}
