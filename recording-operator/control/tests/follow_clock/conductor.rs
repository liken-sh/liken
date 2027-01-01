//! A conductor of a test, that answers as `recorder/CONDUCTOR.md` says. It sends no clock.

use serde_json::{Value, json};
use std::io;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use studio_control::follow_clock::Conductor;
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader, DuplexStream, duplex, split};
use tokio::sync::watch;
use tokio::time::{sleep, timeout};

/// What the test decides, and what arrived.
#[derive(Default)]
pub struct Model {
    /// A state as the conductor's line has it.
    pub state: Value,
    /// Each line that arrived.
    pub got: Vec<String>,
    /// Why each start fails, and what the conductor answers to one that it refuses.
    pub fails: &'static str,
    pub refuses: &'static str,
    /// The answer to each loop, and only to that.
    pub refuses_loop: &'static str,
    /// It refuses the connections, and ends the open ones.
    pub down: bool,
    /// It keeps the connections without a line.
    pub silent: bool,
    pub dials: usize,
}

#[derive(Clone)]
pub struct FakeConductor {
    model: Arc<Mutex<Model>>,
    changed: watch::Sender<()>,
}

impl FakeConductor {
    pub fn new() -> Self {
        let model = Model {
            state: json!({"state": "stopped"}),
            ..Model::default()
        };
        Self {
            model: Arc::new(Mutex::new(model)),
            changed: watch::Sender::new(()),
        }
    }

    pub fn change(&self, act: impl FnOnce(&mut Model)) {
        act(&mut self.model.lock().unwrap());
        self.changed.send_replace(());
    }

    pub fn look<R>(&self, look: impl FnOnce(&Model) -> R) -> R {
        look(&self.model.lock().unwrap())
    }

    /// The end of the bar in which the clock stops.
    pub fn end_bar(&self) {
        self.change(|model| model.state["state"] = "stopped".into());
    }

    /// What the kubelet does with a container that crashed.
    pub async fn restart(&self) {
        self.change(|model| {
            model.state = json!({"state": "stopped"});
            model.down = true;
        });
        sleep(Duration::from_millis(100)).await;
        self.change(|model| model.down = false);
    }

    async fn talk(self, stream: DuplexStream) {
        let (here, mut out) = split(stream);
        let mut lines = BufReader::new(here).lines();
        let mut changed = self.changed.subscribe();
        loop {
            changed.mark_unchanged();
            let (state, down, silent) = self.look(|model| {
                let refused = !model.refuses.is_empty() && !model.got.is_empty();
                let line = if refused {
                    json!({"refused": model.refuses})
                } else {
                    model.state.clone()
                };
                (line, model.down, model.silent)
            });
            if down {
                return;
            }
            if !silent
                && out
                    .write_all(format!("{state}\n").as_bytes())
                    .await
                    .is_err()
            {
                return;
            }
            tokio::select! {
                line = lines.next_line() => {
                    let Ok(Some(line)) = line else { return };
                    let is_loop = line.starts_with(r#"{"do":"loop""#);
                    self.change(|model| model.obey(line));
                    let why = self.look(|model| model.refuses_loop);
                    if is_loop && !why.is_empty() {
                        let answer = json!({"refused": why, "do": "loop"});
                        let _ = out.write_all(format!("{answer}\n").as_bytes()).await;
                    }
                }
                // It repeats its state every ten seconds.
                _ = timeout(Duration::from_secs(10), changed.changed()) => {}
            }
        }
    }
}

impl Model {
    fn is_busy(&self) -> bool {
        self.state["state"] != "stopped"
    }

    fn obey(&mut self, line: String) {
        let command: Value = serde_json::from_str(&line).unwrap();
        self.got.push(line);
        if !self.refuses.is_empty() {
            return;
        }
        let tempo = ["beatsPerMinute", "beats", "unit"];
        match command["do"].as_str().unwrap() {
            "start" => {
                if self.is_busy() || command["run"] == self.state["run"] {
                    return;
                }
                let mut state =
                    json!({"state": "running", "run": command["run"], "bar": {"position": 48000}});
                if !self.fails.is_empty() {
                    state["state"] = "stopped".into();
                    state["reason"] = self.fails.into();
                    state["message"] = "PipeWire has no node named mixer".into();
                }
                for field in tempo {
                    state[field] = command[field].clone();
                }
                state["loop"] = (self.state["loop"] == true).into();
                if command["listen"] == true {
                    state["listening"] = json!({"beat": 1});
                }
                self.state = state;
            }
            "change" if self.is_busy() => {
                for field in tempo {
                    self.state[field] = command[field].clone();
                }
            }
            "loop" => {
                let has_loop = !command["bars"].is_null() || !command["learn"].is_null();
                self.state["loop"] = (self.refuses_loop.is_empty() && has_loop).into();
            }
            "stop" if command["now"] == true => self.state["state"] = "stopped".into(),
            "stop" if self.is_busy() => self.state["state"] = "stopping".into(),
            _ => {}
        }
    }
}

impl Conductor for FakeConductor {
    type Stream = DuplexStream;

    async fn dial(&self) -> io::Result<DuplexStream> {
        let down = {
            let mut model = self.model.lock().unwrap();
            model.dials += 1;
            model.down
        };
        if down {
            return Err(io::ErrorKind::ConnectionRefused.into());
        }
        let (here, there) = duplex(1 << 16);
        tokio::spawn(self.clone().talk(there));
        Ok(here)
    }
}
