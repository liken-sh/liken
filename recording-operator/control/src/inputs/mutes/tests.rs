use std::collections::BTreeSet;

use recording::{Mixer, MixerStatus};
use serde_json::json;

use super::{Fault, Mutes};
use crate::fake_api::Reply;
use crate::requests::NO_ANSWER;
use crate::requests::desk::{Desk, nobody, settle, wait};
use crate::time::Span;

const LIMIT: Span = Span::seconds(3);
const NOT_SURE: &str = "Not sure that worked. Check the mixer";

/// Has two mixers, rack and stage, and the part of `control` that mutes their inputs.
struct Mixers {
    desk: Desk,
    mutes: Mutes,
}

fn mixers() -> Mixers {
    let desk = Desk::new();
    desk.api.define::<Mixer>();
    for name in ["rack", "stage"] {
        desk.api
            .put::<Mixer>(json!({"metadata": {"name": name}, "spec": {}, "status": {
                "model": "Example 18",
                "inputs": [
                    {"number": 1, "muted": false}, {"number": 2, "muted": false},
                    {"number": 3, "muted": false}, {"number": 9, "muted": false},
                ],
                "behringer": {"aux": {"muted": false}},
            }}));
    }
    let mutes = Mutes::start(
        desk.cluster(),
        desk.clock.clone(),
        &desk.underway,
        nobody(),
        desk.log(),
    );
    Mixers { desk, mutes }
}

impl Mixers {
    fn press(&self, mixer: &str, inputs: &[&str], muted: bool) {
        let inputs: Vec<_> = inputs.iter().map(|&input| input.to_owned()).collect();
        self.mutes.press(mixer, &inputs, muted);
    }

    fn mixer(&self, name: &str) -> Mixer {
        serde_json::from_value(self.desk.api.get::<Mixer>("", name).unwrap()).unwrap()
    }

    fn commands(&self, mixer: &str) -> std::collections::BTreeMap<String, recording::MuteCommand> {
        let status: MixerStatus = self.mixer(mixer).status;
        status.commands.unwrap_or_default().mute
    }

    /// Acts as `studio-operator` for every command on the rack.
    fn answer(&self, result: &str, reason: &str) {
        let results: serde_json::Map<_, _> = self
            .commands("rack")
            .into_iter()
            .map(|(input, held)| {
                let result = json!({"id": held.id, "result": result, "reason": reason});
                (input, result)
            })
            .collect();
        self.desk.api.edit::<Mixer>("", "rack", |mixer| {
            mixer["status"]["results"] = json!({"mute": results});
        });
    }

    /// Shows `control` what the watch has, and returns the faults.
    fn look(&self) -> Vec<Fault> {
        self.mutes.look(&[self.mixer("rack"), self.mixer("stage")]);
        self.mutes.take()
    }

    fn waiting(&self) -> usize {
        self.mutes.0.state().presses.len()
    }
}

fn fault(mixer: &str, input: &str, message: &str) -> Fault {
    Fault {
        mixer: mixer.into(),
        inputs: vec![input.into()],
        message: message.into(),
    }
}

#[tokio::test(start_paused = true)]
async fn one_key_mutes_three_microphones_with_one_patch() {
    let mixers = mixers();
    mixers.press("rack", &["1", "2", "3"], true);
    settle().await;
    let commands = mixers.commands("rack");
    let ids: BTreeSet<_> = commands.values().map(|command| command.id.len()).collect();
    assert_eq!(ids, [26].into());
    let ids: BTreeSet<_> = commands.values().map(|command| &command.id).collect();
    assert_eq!((ids.len(), commands.len()), (3, 3));
    let pressed = mixers.desk.clock.now().into();
    assert!(
        commands
            .values()
            .all(|held| held.muted && held.at == pressed)
    );
    let writes = mixers.desk.api.writes();
    assert_eq!(mixers.desk.writes(), ["PATCH mixers/rack/status"]);
    assert_eq!(
        writes[0].parameter("fieldManager"),
        Some("recording-operator-keys")
    );
    assert_eq!(mixers.mutes.wanted("rack", "2"), Some(true));
    mixers.answer("Confirmed", "");
    assert_eq!(mixers.look(), []);
    assert_eq!(
        (mixers.waiting(), mixers.mutes.wanted("rack", "2")),
        (0, None)
    );
}

/// The log has the cause, and never the input.
#[tokio::test(start_paused = true)]
async fn what_studio_operator_says_about_a_mute() {
    for (reason, message) in [
        ("Unreachable", "The mixer isn't responding"),
        ("NotConfirmed", NOT_SURE),
        ("UnknownInput", "The mixer doesn't have that input"),
        ("Expired", NO_ANSWER),
        (
            "Locked",
            "That didn't work: studio-operator says \"Locked\"",
        ),
    ] {
        let mixers = mixers();
        mixers.press("rack", &["9"], true);
        settle().await;
        mixers.answer("Failed", reason);
        assert_eq!(mixers.look(), [fault("rack", "9", message)]);
        assert_eq!(mixers.waiting(), 0);
        let line = format!("muting at the Mixer rack: studio-operator says \"{reason}\"");
        assert_eq!(mixers.desk.logs(), [line]);
    }
}

#[tokio::test(start_paused = true)]
async fn what_the_api_server_says_about_a_mute() {
    let refused = |status| Reply::Refused {
        status,
        reason: "Invalid",
        message: "Mixer rack is invalid: status.commands.mute.9.at".into(),
    };
    let quoted = "That didn't work: Mixer rack is invalid: status.commands.mute.9.at";
    for (reply, at_once, later, cause) in [
        (
            refused(403),
            Some(quoted),
            None,
            "the API server refused it with 403",
        ),
        (
            refused(422),
            Some(quoted),
            None,
            "the API server refused it with 422",
        ),
        (
            refused(404),
            Some("There's no Mixer named rack"),
            None,
            "the cluster has no such Mixer",
        ),
        (
            refused(500),
            None,
            Some(NO_ANSWER),
            "the API server answered with 500",
        ),
        (
            Reply::Broken,
            None,
            Some(NO_ANSWER),
            "the API server didn't answer",
        ),
        (
            Reply::Lost,
            None,
            Some(NOT_SURE),
            "studio-operator didn't answer",
        ),
        (
            Reply::Usual,
            None,
            Some(NOT_SURE),
            "studio-operator didn't answer",
        ),
    ] {
        let mixers = mixers();
        let given = reply.clone();
        mixers.desk.api.answer(move |_| given.clone());
        mixers.press("rack", &["9"], true);
        settle().await;
        let fault = |message: Option<&str>| -> Vec<Fault> {
            message
                .map(|message| fault("rack", "9", message))
                .into_iter()
                .collect()
        };
        assert_eq!(mixers.look(), fault(at_once), "{reply:?}");
        wait(LIMIT - Span::millis(1)).await;
        assert_eq!(mixers.look(), [], "{reply:?}");
        wait(Span::millis(1)).await;
        assert_eq!(mixers.look(), fault(later), "{reply:?}");
        assert_eq!(mixers.waiting(), 0);
        let log = mixers.desk.logs().join("\n");
        assert!(log.contains(cause), "{log}");
        assert!(!log.contains(".9.") && !log.contains("\"9\""), "{log}");
    }
}

#[tokio::test(start_paused = true)]
async fn an_old_crd_has_no_commands() {
    let mixers = mixers();
    mixers.desk.api.prune::<Mixer>("status.commands");
    mixers.press("rack", &["9"], true);
    settle().await;
    let want = fault("rack", "9", "Update studio-operator to mute from here");
    assert_eq!(mixers.look(), [want]);
}

#[tokio::test(start_paused = true)]
async fn a_mixer_that_is_gone() {
    let mixers = mixers();
    mixers.press("attic", &["aux"], true);
    settle().await;
    assert_eq!(
        mixers.look(),
        [fault("attic", "aux", "There's no Mixer named attic")]
    );
}

/// The second press replaces the first one, also when that one is still on its way.
#[tokio::test(start_paused = true)]
async fn two_quick_presses_on_one_input_end_with_the_second() {
    let mixers = mixers();
    mixers.press("rack", &["1", "9"], true);
    settle().await;
    mixers.press("rack", &["9"], false);
    assert_eq!(mixers.mutes.wanted("rack", "9"), Some(false));
    settle().await;
    let commands = mixers.commands("rack");
    assert!(commands["1"].muted && !commands["9"].muted);
    mixers.answer("Failed", "Unreachable");
    let message = "The mixer isn't responding";
    let want = [fault("rack", "1", message), fault("rack", "9", message)];
    assert_eq!(mixers.look(), want);
}

#[tokio::test(start_paused = true)]
async fn presses_on_two_mixers_and_inputs_all_arrive() {
    let mixers = mixers();
    mixers.press("rack", &["1"], true);
    mixers.press("stage", &["1"], true);
    mixers.press("rack", &["aux"], true);
    settle().await;
    assert_eq!(mixers.commands("rack").len(), 2);
    assert_eq!(mixers.commands("stage").len(), 1);
    assert_eq!(mixers.desk.writes().len(), 2);
}

/// A press that waited for the one before it would mute an input when nobody expects it any
/// more.
#[tokio::test(start_paused = true)]
async fn a_mute_that_waited_too_long_is_never_sent() {
    let mixers = mixers();
    mixers.desk.api.answer(|_| Reply::Never);
    mixers.press("rack", &["1"], true);
    settle().await;
    mixers.press("rack", &["9"], true);
    wait(LIMIT).await;
    mixers.desk.api.recover();
    wait(LIMIT).await;
    mixers.look();
    assert_eq!((mixers.waiting(), mixers.desk.writes().len()), (0, 1));
}

/// A result can get lost, and somebody else can give a newer command.
#[tokio::test(start_paused = true)]
async fn the_mixer_counts_when_the_result_is_lost() {
    let changes = [
        ("/status/inputs/3/muted", json!(true)),
        ("/status/commands/mute/9/id", json!("another")),
    ];
    for (field, value) in changes {
        let mixers = mixers();
        mixers.press("rack", &["9"], true);
        settle().await;
        assert_eq!(mixers.look(), []);
        mixers.desk.api.edit::<Mixer>("", "rack", |mixer| {
            *mixer.pointer_mut(field).unwrap() = value;
        });
        wait(LIMIT).await;
        assert_eq!((mixers.look(), mixers.waiting()), (vec![], 0), "{field}");
    }
}

/// The next `control` knows nothing of the press, so its request doesn't arrive later.
#[tokio::test(start_paused = true)]
async fn a_mute_ends_with_control() {
    let mixers = mixers();
    let late = std::time::Duration::from_secs(1);
    mixers.desk.api.answer(move |_| Reply::Late(late));
    mixers.press("rack", &["9"], true);
    settle().await;
    let began = mixers.desk.clock.now();
    mixers.desk.underway.end().await;
    assert_eq!(mixers.desk.clock.now(), began);
}
