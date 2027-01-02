//! The program `media-sidecar remote` itself.

use std::process::{Command, Output, Stdio};

use mqtt_client::fake_broker::FakeBroker;

fn remote(variables: &[(&str, &str)]) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_media-sidecar"));
    command.arg("remote").envs(variables.iter().copied());
    command.stdout(Stdio::piped()).stderr(Stdio::piped());
    command
}

fn problem(output: &Output) -> (Option<i32>, String) {
    let text = String::from_utf8(output.stderr.clone()).unwrap();
    (output.status.code(), text)
}

const SOFA: [(&str, &str); 2] = [
    ("MEDIA_REMOTE_NAMESPACE", "house"),
    ("MEDIA_REMOTE_NAME", "sofa"),
];

#[test]
fn a_pod_without_its_variables_says_so() {
    let output = remote(&SOFA).output().unwrap();
    let want = "remote: MEDIA_REMOTE_NAMESPACE, MEDIA_REMOTE_NAME, and MEDIA_BUS_ADDRESS must all be set. The operator sets them in every Remote pod\n";
    assert_eq!(problem(&output), (Some(1), want.to_string()));
}

#[test]
fn an_address_that_is_no_url_is_refused() {
    let mut command = remote(&SOFA);
    let output = command.env("MEDIA_BUS_ADDRESS", "bus:1883").output();
    let (code, text) = problem(&output.unwrap());
    assert_eq!(code, Some(1));
    assert!(
        text.starts_with("remote: reading MEDIA_BUS_ADDRESS: "),
        "{text}"
    );
}

/// The broker publishes the will of a client that ends without a goodbye, so the
/// controller is offline.
#[test]
fn a_stop_ends_the_program_and_leaves_the_will_to_the_broker() {
    let broker = FakeBroker::new();
    let mut command = remote(&SOFA);
    command.env("MEDIA_BUS_ADDRESS", broker.address());
    command.env("MEDIA_TOPIC_BASE", "base");
    let program = command.spawn().unwrap();
    let mut session = broker.accept();
    assert_eq!(session.client_id(), "remote/house/sofa");
    let will = (
        "base/remotes/house/sofa/availability".to_string(),
        b"offline".to_vec(),
    );
    assert_eq!(session.will(), Some(will));
    let mut messages = [0; 2].map(|_| {
        let message = session.next_message().unwrap();
        (message.topic, message.payload)
    });
    messages.sort();
    let want = [("availability", b"online".to_vec()), ("codes", Vec::new())];
    let want = want.map(|(kind, payload)| (format!("base/remotes/house/sofa/{kind}"), payload));
    assert_eq!(messages, want);

    let stop = Command::new("kill").arg(program.id().to_string()).status();
    assert!(stop.unwrap().success());
    assert_eq!(session.sent(), None);
    let address = broker.address();
    let connected = format!("bus: connected to {address} as \"remote/house/sofa\"\n");
    let output = program.wait_with_output().unwrap();
    assert_eq!(problem(&output), (Some(0), connected));
}

#[test]
fn another_mode_gives_the_usage() {
    let program = env!("CARGO_BIN_EXE_media-sidecar");
    let output = Command::new(program).arg("other").output().unwrap();
    assert_eq!(output.status.code(), Some(1));
    assert!(problem(&output).1.starts_with("usage: media-sidecar "));
}
