use serde_json::json;

use super::*;

/// A studio whose tuner starts, answers, and goes. The time goes in seconds.
struct Evening {
    tuning: Tuning,
    recorder: Recorder,
    studio: Studio,
    now: Time,
    answered_at: Option<Time>,
}

impl Evening {
    /// `reason` is why the operator has no tuner that answers.
    fn new(reason: &str) -> Self {
        let recorder = serde_json::from_value(json!({
            "metadata": {"name": "practice", "namespace": "music"},
            "spec": {"studio": "practice-room", "screen": {}, "tuner": {"referenceHertz": 440}},
            "status": {"tunerAddress": "music.practice-tuner-1:8080", "conditions": [
                {"type": "TunerReady", "status": "False", "reason": reason, "message": "No pod yet"},
            ]},
        }));
        let studio = serde_json::from_value(json!({
            "metadata": {"name": "practice-room", "namespace": "music", "generation": 1},
            "spec": {"sources": [{"mixer": "rack", "channels": [{"number": 1, "name": "vocal"}]}]},
            "status": {
                "sources": [{"name": "rack", "source": "node-1-usb-mixer"}],
                "conditions": [
                    {"type": "Ready", "status": "True", "reason": "SourcesReady", "observedGeneration": 1},
                ],
            },
        }));
        Self {
            tuning: Tuning::default(),
            recorder: recorder.unwrap(),
            studio: studio.unwrap(),
            now: Time::from_nanoseconds(1_797_898_502_000_000_000),
            answered_at: None,
        }
    }

    fn mixer(&mut self, status: &str) {
        self.studio.status.conditions[0].status = status.into();
        self.studio.status.conditions[0].reason = "SourceNotReady".into();
        self.studio.status.conditions[0].message = "Turn the mixer on".into();
    }

    /// Lets some seconds go by, and returns what the page says about the tuner then.
    fn after(&mut self, seconds: i64) -> (String, String) {
        self.now = self.now + Span::seconds(seconds);
        let (recorder, studio) = (Some(&self.recorder), Some(&self.studio));
        let said = self.answered_at.map(|answered_at| Said {
            state: LISTENING,
            message: "",
            pitches: &[],
            at: answered_at,
            answered_at,
        });
        self.tuning.look(recorder, studio, "", said, self.now);
        let mut line = Line {
            state: State::Ready,
            ..Line::default()
        };
        self.tuning
            .draw(&mut line, recorder, studio, said, self.now);
        let tuner = line.tuner.unwrap();
        (tuner.state, tuner.message.unwrap_or_default())
    }
}

fn starts() -> (String, String) {
    (STARTING.to_owned(), String::new())
}

fn fails(why: &str) -> (String, String) {
    (FAILED.to_owned(), format!("{CANT_LISTEN}{why}"))
}

/// The tuner's pod ends with the mixer. A new one takes a while, and that isn't a fault.
#[test]
fn a_mixer_that_comes_back_waits_for_a_new_pod() {
    let mut evening = Evening::new("Unschedulable");
    evening.mixer("False");
    evening.after(0);
    assert!(evening.after(60).1.contains("Turn the mixer on"));
    evening.mixer("True");
    assert_eq!(evening.after(0), starts());
    assert_eq!(evening.after(59), starts());
    assert_eq!(evening.after(1), fails("No pod yet"));

    evening.answered_at = Some(evening.now);
    assert_eq!(evening.after(0).0, LISTENING);
    assert_eq!(evening.after(9).0, LISTENING);
    assert_eq!(evening.after(1), fails("No pod yet"));
}

#[test]
fn a_fault_that_only_a_person_can_end_shows_soon() {
    let mut evening = Evening::new("NoPlayback");
    evening.mixer("False");
    evening.after(0);
    evening.mixer("True");
    assert_eq!(evening.after(9), starts());
    assert_eq!(evening.after(10), fails("No pod yet"));
}

#[test]
fn a_tuner_that_never_came_isnt_one_that_starts() {
    let mut evening = Evening::new("Unschedulable");
    evening.after(0);
    assert_eq!(evening.after(9), starts());
    assert_eq!(evening.after(1), fails("No pod yet"));
}

#[test]
fn the_name_of_a_pitch() {
    let off = |cents: f64| 440.0 * (cents / 1200.0).exp2();
    for (hertz, reference, before, note, cents, shown) in [
        (440.0, 440.0, None, 69, 0.0, 440.0),
        (off(-0.01), 440.0, None, 69, 0.0, 440.0),
        // The low B of a bass.
        (30.87, 440.0, None, 23, 0.1, 30.87),
        (440.0, 442.0, None, 69, -7.9, 440.0),
        // Around the middle between two notes, the one before stays.
        (off(51.0), 440.0, None, 70, -49.0, 453.15),
        (off(51.0), 440.0, Some(69), 69, 50.0, 453.15),
        (off(49.0), 440.0, Some(70), 70, -50.0, 452.63),
        (off(56.0), 440.0, Some(69), 70, -44.0, 454.47),
    ] {
        let pitch = pitch_of(hertz, reference, before);
        assert_eq!(
            (pitch.note, pitch.cents, pitch.hertz),
            (note, cents, Some(shown))
        );
        assert_eq!(pitch.cents.is_sign_negative(), cents < 0.0);
    }
}
