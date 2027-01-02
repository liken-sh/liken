//! weston's arguments and environment. `testdata/weston.json` has what weston gets.

use std::collections::HashMap;
use std::ffi::OsStr;
use std::path::Path;

use display_compositor::weston::Weston;
use serde::Deserialize;

#[derive(Deserialize)]
struct Case {
    name: String,
    card: String,
    container: Option<HashMap<String, String>>,
    arguments: Vec<String>,
    environment: HashMap<String, String>,
}

#[test]
fn weston_gets_the_arguments_and_the_environment_that_the_go_program_gave_it() {
    let cases: Vec<Case> = serde_json::from_str(include_str!("../testdata/weston.json")).unwrap();
    assert!(cases.len() >= 12);
    for case in cases {
        let container = case.container.unwrap_or_default();
        let config = Path::new("/etc/weston/weston.ini");
        let weston = Weston::new(Path::new("/usr/bin/weston"), &case.card, config, |name| {
            container.get(name).cloned()
        });
        let command = weston.command();

        let program = command.get_program().to_str().unwrap();
        let arguments = command
            .get_args()
            .map(|argument| argument.to_str().unwrap());
        assert_eq!(
            [program].into_iter().chain(arguments).collect::<Vec<_>>(),
            case.arguments,
            "{}",
            case.name
        );
        // The child inherits the rest of the container's environment.
        let mut environment = container.clone();
        let text = |value: &OsStr| value.to_str().unwrap().to_owned();
        environment.extend(
            command
                .get_envs()
                .map(|(name, value)| (text(name), text(value.unwrap()))),
        );
        assert_eq!(environment, case.environment, "{}", case.name);
    }
}
