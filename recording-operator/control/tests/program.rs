//! The command line of the program, and what it says when the pod isn't as it should be.

use std::process::{Command, Output};

fn run(arguments: &[&str], environment: &[(&str, &str)]) -> Output {
    Command::new(env!("CARGO_BIN_EXE_studio-control"))
        .args(arguments)
        .env_remove("KUBERNETES_SERVICE_HOST")
        .env_remove("RECORDER_NAME")
        .env_remove("POD_NAMESPACE")
        .envs(environment.iter().copied())
        .output()
        .unwrap()
}

#[test]
fn it_says_how_to_use_it() {
    let said = run(&["--help"], &[]);
    assert!(said.status.success());
    assert!(String::from_utf8_lossy(&said.stdout).starts_with("Usage: studio-control "));
}

#[test]
fn another_command_line_is_refused() {
    for arguments in [&[][..], &["dance"], &["follow-clock", "now"]] {
        let said = run(arguments, &[]);
        assert_eq!(said.status.code(), Some(2), "{arguments:?}");
        assert!(String::from_utf8_lossy(&said.stderr).starts_with("Usage: "));
    }
}

/// `eprintln!` panics when nobody reads the log any more.
#[test]
fn it_needs_nobody_who_reads_its_log() {
    let (reader, writer) = std::io::pipe().unwrap();
    drop(reader);
    let mut program = Command::new(env!("CARGO_BIN_EXE_studio-control"));
    program.arg("follow-clock").env_remove("RECORDER_NAME");
    let ended = program.stderr(writer).status().unwrap();
    assert_eq!(ended.code(), Some(1));
}

#[test]
fn follow_clock_says_what_its_pod_lacks() {
    let named = [("RECORDER_NAME", "practice"), ("POD_NAMESPACE", "music")];
    let cases = [
        (&named[..1], "RECORDER_NAME and POD_NAMESPACE must be set"),
        (&named[..], "KUBERNETES_SERVICE_HOST"),
    ];
    for (environment, want) in cases {
        let said = run(&["follow-clock"], environment);
        let words = String::from_utf8_lossy(&said.stderr).into_owned();
        assert_eq!(said.status.code(), Some(1), "{words}");
        assert!(words.contains(want), "it says {words}");
    }
}
