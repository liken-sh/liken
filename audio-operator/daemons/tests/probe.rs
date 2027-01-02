//! The startup probe of WirePlumber's container, run as the kubelet runs it.
//! `testdata/probe.json` has what the probe prints and the status that it exits with.

mod bus;

use std::process::Command;

use bus::{FakeBus, State};
use serde::Deserialize;
use supervise::scene::Scene;

#[derive(Deserialize)]
struct Case {
    name: String,
    bus: String,
    output: String,
    status: i32,
}

#[test]
fn the_probe_fails_only_where_a_restart_helps() {
    let cases: Vec<Case> = serde_json::from_str(include_str!("../testdata/probe.json")).unwrap();
    for case in cases {
        let scene = Scene::default();
        let registered = State {
            adapter: true,
            registered: true,
            ..State::default()
        };
        let state = match case.bus.as_str() {
            "registered" => Some(registered),
            "unregistered" => Some(State {
                registered: false,
                ..registered
            }),
            "no-adapter" => Some(State {
                adapter: false,
                ..registered
            }),
            "silent" => Some(State {
                hangs: "GetManagedObjects",
                ..registered
            }),
            _ => None,
        };
        let _bus = state.map(|state| FakeBus::start(&scene.path("bus"), state));
        let address = match case.bus.as_str() {
            "none" => String::new(),
            _ => format!("unix:path={}", scene.path("bus").display()),
        };
        let output = Command::new(env!("CARGO_BIN_EXE_audio-daemons"))
            .arg("endpoints-registered")
            .env("DBUS_SYSTEM_BUS_ADDRESS", address)
            .output()
            .unwrap();
        let text = String::from_utf8([output.stdout, output.stderr].concat()).unwrap();

        assert_eq!(output.status.code(), Some(case.status), "{}", case.name);
        // The reason after the colon comes from the library, and has other words.
        let words = |text: &str| text.split(": ").next().unwrap().trim_end().to_owned();
        assert_eq!(words(&text), words(&case.output), "{}", case.name);
        assert_eq!(text.matches('\n').count(), 1, "{text}");
    }
}
