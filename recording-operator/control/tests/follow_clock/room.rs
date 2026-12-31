//! A Recorder with a clock, the `follow-clock` of its pod, and its conductor.

use crate::conductor::FakeConductor;
use recording::Recorder;
use serde_json::{Value, json};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use studio_control::cluster::{Watch, watch_one};
use studio_control::fake_api::FakeApi;
use studio_control::follow_clock::Program;
use studio_control::state_lines::Source;
use tokio::task::AbortHandle;
use tokio::time::sleep;

pub const USUAL: &str = r#""beatsPerMinute":100,"beats":4,"unit":4"#;

pub struct Room {
    pub api: FakeApi,
    pub conductor: FakeConductor,
    running: Mutex<Option<Running>>,
    program: Mutex<Arc<Program>>,
    pub log: Arc<Mutex<Vec<String>>>,
}

struct Running {
    connection: AbortHandle,
    _watch: Watch<Recorder>,
}

impl Drop for Running {
    fn drop(&mut self) {
        self.connection.abort();
    }
}

impl Room {
    /// A Recorder with this `spec.clock`, and a program that has read it.
    pub async fn with(clock: Value) -> Self {
        let api = FakeApi::new();
        api.define::<Recorder>();
        let mut clock = clock;
        clock["name"] = "band".into();
        clock["playback"] = "computer".into();
        api.put::<Recorder>(json!({"metadata": {"namespace": "music", "name": "practice"}, "spec": {"clock": clock}}));
        Self::of(api).await
    }

    pub async fn of(api: FakeApi) -> Self {
        let log = Arc::default();
        let room = Self {
            conductor: FakeConductor::new(),
            running: Mutex::new(None),
            program: Mutex::new(program(&api, &log)),
            api,
            log,
        };
        room.start_program().await;
        room
    }

    /// What the kubelet does when the container of `follow-clock` ended.
    pub async fn start_program(&self) {
        let program = program(&self.api, &self.log);
        *self.program.lock().unwrap() = Arc::clone(&program);
        let hearing = Arc::clone(&program);
        let watch = watch_one::<Recorder>(
            &self.api.cluster(),
            "music",
            "practice",
            move |recorder| hearing.hear_recorder(recorder.as_deref()),
            |_| (),
        );
        let conductor = self.conductor.clone();
        let task = tokio::spawn(async move { program.follow(&conductor).await });
        *self.running.lock().unwrap() = Some(Running {
            connection: task.abort_handle(),
            _watch: watch,
        });
        wait(1).await;
    }

    pub fn stop_program(&self) {
        *self.running.lock().unwrap() = None;
    }

    /// Changes `spec.clock` as the keys do.
    pub async fn set(&self, act: impl FnOnce(&mut Value)) {
        let change = |recorder: &mut Value| act(&mut recorder["spec"]["clock"]);
        self.api.edit::<Recorder>("music", "practice", change);
        wait(1).await;
    }

    pub async fn start(&self) -> String {
        let at = self.api.now().to_string();
        self.set(|clock| clock["startAt"] = at.clone().into()).await;
        at
    }

    pub async fn stop(&self) {
        self.set(|clock| remove(clock, "startAt")).await;
    }

    pub fn commands(&self) -> Vec<String> {
        self.conductor.look(|model| model.got.clone())
    }

    /// What it says to the operator.
    pub fn says(&self) -> Value {
        let program = Arc::clone(&self.program.lock().unwrap());
        serde_json::from_str(&program.line()).unwrap()
    }

    #[track_caller]
    pub fn expect(&self, state: &str, reason: &str) {
        let says = self.says();
        let got = (&says["state"], says["reason"].as_str().unwrap_or_default());
        assert_eq!(got, (&state.into(), reason), "{says}");
    }
}

fn program(api: &FakeApi, log: &Arc<Mutex<Vec<String>>>) -> Arc<Program> {
    let (api, log) = (api.clone(), Arc::clone(log));
    let program = Program::new(
        move || api.now(),
        move |line| log.lock().unwrap().push(line),
    );
    Arc::new(program)
}

pub fn remove(object: &mut Value, field: &str) {
    object.as_object_mut().unwrap().remove(field);
}

pub async fn wait(seconds: u64) {
    sleep(Duration::from_secs(seconds)).await;
}

pub fn start_command(at: &str, tempo: &str) -> String {
    format!(r#"{{"do":"start","run":"{at}",{tempo}}}"#)
}
