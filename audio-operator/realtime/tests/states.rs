//! The states that the hook gets on its standard input. `testdata/states.json` has
//! each state and the answer to it.

use std::io::{Read, Write};
use std::process::{Child, Command, Stdio};

use serde_json::Value;

const REFUSED: &str = "audio.liken.sh: the container starts without realtime priority: ";

fn hook(stderr: Stdio) -> Child {
    Command::new(env!("CARGO_BIN_EXE_allow-realtime"))
        .stdin(Stdio::piped())
        .stderr(stderr)
        .spawn()
        .expect("the hook starts")
}

/// Every state gives status 0, and one line for a person.
#[test]
fn a_state_that_the_hook_cannot_use_lets_the_container_start() {
    let states: Value = serde_json::from_str(include_str!("../testdata/states.json")).unwrap();
    for case in states.as_array().unwrap() {
        let mut hook = hook(Stdio::piped());
        let state = case["state"].as_str().unwrap();
        hook.stdin
            .take()
            .unwrap()
            .write_all(state.as_bytes())
            .unwrap();
        let output = hook.wait_with_output().unwrap();
        let line = String::from_utf8(output.stderr).unwrap();

        assert_eq!(
            output.status.code(),
            case["status"].as_i64().map(|status| status as i32),
            "{case}"
        );
        assert!(
            line.starts_with(REFUSED) && case["line"].as_str().unwrap().starts_with(REFUSED),
            "{case}: {line}"
        );
        assert_eq!(line.matches('\n').count(), 1, "{case}: {line}");
    }
}

/// The kernel gives no process an id this high.
#[test]
fn the_error_of_a_process_that_ended_comes_from_the_kernel() {
    let mut hook = hook(Stdio::piped());
    hook.stdin
        .take()
        .unwrap()
        .write_all(br#"{"pid": 2147483647}"#)
        .unwrap();
    let output = hook.wait_with_output().unwrap();
    assert_eq!(output.status.code(), Some(0));
    assert!(
        String::from_utf8_lossy(&output.stderr).contains("os error 3"),
        "{output:?}"
    );
}

/// Only a privileged process may raise a limit, so for another user the test sees the kernel's
/// refusal. The smoke check of the image runs the hook as root in CI.
#[test]
fn the_hook_raises_the_limit_of_the_process() {
    let mut container = Command::new("cat").stdin(Stdio::piped()).spawn().unwrap();
    // The state that runc 1.5.3 writes to a createRuntime hook.
    let state = format!(
        r#"{{"ociVersion": "1.3.0", "id": "recorder", "status": "creating", "pid": {},
  "bundle": "/run/k3s/containerd/recorder", "annotations": {{"io.kubernetes.cri.container-type": "container"}}}}"#,
        container.id()
    );
    let mut hook = hook(Stdio::piped());
    hook.stdin
        .take()
        .unwrap()
        .write_all(state.as_bytes())
        .unwrap();
    let output = hook.wait_with_output().unwrap();
    let limits = std::fs::read_to_string(format!("/proc/{}/limits", container.id())).unwrap();
    drop(container.stdin.take());
    container.wait().unwrap();

    assert_eq!(output.status.code(), Some(0));
    let refused = String::from_utf8(output.stderr).unwrap();
    if refused.is_empty() {
        let limit = limits
            .lines()
            .find(|line| line.starts_with("Max realtime priority"))
            .unwrap();
        assert_eq!(
            limit.split_whitespace().skip(3).collect::<Vec<_>>(),
            ["83", "83"]
        );
    } else {
        assert!(refused.contains("os error 1"), "{refused}");
    }
}

/// runc closes the pipe after the state. A runtime that doesn't must not wait for the hook.
#[test]
fn the_hook_does_not_wait_for_the_end_of_the_input() {
    let mut hook = hook(Stdio::piped());
    let mut input = hook.stdin.take().unwrap();
    input.write_all(b"{}").unwrap();
    let mut line = String::new();
    // The line ends when the hook does, while the input is still open.
    hook.stderr
        .take()
        .unwrap()
        .read_to_string(&mut line)
        .unwrap();
    assert!(line.starts_with(REFUSED), "{line}");
    assert_eq!(hook.wait().unwrap().code(), Some(0));
    drop(input);
}

#[test]
fn a_closed_standard_error_changes_nothing() {
    let mut hook = hook(Stdio::piped());
    drop(hook.stderr.take());
    drop(hook.stdin.take());
    assert_eq!(hook.wait().unwrap().code(), Some(0));
}
