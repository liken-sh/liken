//! The command sidecar runs beside mpv in a playback pod. It takes what people ask for
//! from the message bus, drives mpv through its JSON IPC socket, and reports what mpv
//! plays. It has no credentials of the API, so the operator reads the reports from the
//! bus and writes the `Play`.
//!
//! A press of a remote acts only while the remote's focus mark is this pod's `Player`.
//! Any program can publish on the `Play`'s commands topic, so a phone controls a film in
//! the same way as a remote.

mod decode;
mod keys;
mod languages;
mod order;
mod playback;
mod report;
mod requests;
mod settings;
mod socket;
mod subtitles;
mod versions;

use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use metricsport::Scrape;
use mqtt_client::{Client, Event, Options};
use tokio::net::TcpListener;
use tokio::signal::unix::{Signal, SignalKind, signal};
use tokio::sync::mpsc;
use tokio::time::Instant;

use crate::logline;
use decode::Decode;
use playback::{Effect, Now, Playback};
use settings::Settings;
use socket::FromMpv;
use versions::Versions;

/// The directory on the volume that the sidecar shares with mpv, for the saved version.
/// The variable is for a run outside a pod.
const DIRECTORY_VARIABLE: &str = "MEDIA_IPC_DIRECTORY";
const DIRECTORY: &str = "/ipc";

/// How long the quit can take to leave, when mpv reads no more.
const LAST_LINE: Duration = Duration::from_millis(100);

/// How long the last messages can take to reach the broker. The kubelet kills the pod
/// 5 s after its SIGTERM, and the first second goes to the fade and the end of mpv.
const LAST_MESSAGES: Duration = Duration::from_secs(3);

/// Runs until mpv closes its socket or the pod gets a SIGTERM.
pub async fn run() -> ExitCode {
    match serve().await {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("command: {error}");
            ExitCode::FAILURE
        }
    }
}

async fn serve() -> Result<(), String> {
    // The program is PID 1 in its container, and the kernel ignores a signal that PID 1
    // has no handler for. So the handler comes first.
    let handled = |kind| signal(kind).map_err(|error| format!("handling signals: {error}"));
    let mut stops = [
        handled(SignalKind::terminate())?,
        handled(SignalKind::interrupt())?,
    ];

    let variable = |name: &str| {
        let value = std::env::var_os(name)?;
        Some(value.to_string_lossy().into_owned())
    };
    let now = progress_clock::now();
    let settings = Settings::read(variable, now)?;
    let directory = PathBuf::from(variable(DIRECTORY_VARIABLE).unwrap_or(DIRECTORY.to_string()));
    let versions = Versions::open(&directory, settings.clock, now)
        .map_err(|error| format!("starting the progress clock: {error}"))?;

    let offline = settings.availability("offline");
    let options = Options::new(&settings.bus_address, settings.client_id.as_str())
        .map_err(|error| format!("reading MEDIA_BUS_ADDRESS: {error}"))?
        .will(&settings.topics.availability, offline)
        .subscribe(settings.filters())
        .log(|line| eprintln!("bus: {line}"));
    let connected = format!(
        "bus: connected to {} as {:?}",
        settings.bus_address, settings.client_id
    );
    let (client, events, connection) = mqtt_client::open(options);
    tokio::spawn(connection.run());

    let decode = Arc::new(Mutex::new(Decode::default()));
    serve_metrics(&settings, &decode).await;

    let playback = Playback::start(settings, versions, decode);
    play(
        playback,
        &directory,
        &client,
        (events, connected),
        &mut stops,
    )
    .await;
    if let Err(error) = client.close(LAST_MESSAGES).await {
        eprintln!("command: {error}");
    }
    Ok(())
}

// There is no listener without an address. A port that cannot open loses the metrics and
// not the film.
async fn serve_metrics(settings: &Settings, decode: &Arc<Mutex<Decode>>) {
    let address = settings.metrics_address.clone();
    if address.is_empty() {
        return;
    }
    let listener = match TcpListener::bind(&address).await {
        Ok(listener) => listener,
        Err(error) => {
            eprintln!("command: serving metrics on {address}: {error}");
            return;
        }
    };
    let (decode, version) = (decode.clone(), settings.version.clone());
    let scrape = move || {
        let mut scrape = Scrape::default();
        scrape.build("media-command", &version);
        (decode.lock().unwrap_or_else(PoisonError::into_inner)).write(&mut scrape);
        scrape.process();
        scrape.text()
    };
    tokio::spawn(metricsport::serve(listener, scrape, || true));
}

async fn play(
    mut playback: Playback,
    directory: &Path,
    client: &Client,
    (mut events, connected): (mqtt_client::Events, String),
    stops: &mut [Signal; 2],
) {
    let started = Instant::now();
    let now = || Now {
        elapsed: started.elapsed(),
        unix: progress_clock::now(),
    };
    let (sender, mut from_mpv) = mpsc::channel(16);
    let socket = Path::new(mpv_ipc::SOCKET_PATH)
        .file_name()
        .unwrap_or_default();
    tokio::spawn(socket::read(directory.join(socket), sender));
    let (to_mpv, mut lines) = mpsc::unbounded_channel();
    let mut to_mpv = Some(to_mpv);
    let mut writer = None;

    while to_mpv.is_some() {
        for effect in playback.effects() {
            match (effect, &to_mpv) {
                (Effect::Mpv(line), Some(mpv)) => {
                    let _ = mpv.send(line);
                }
                (Effect::Done, _) => to_mpv = None,
                (effect, _) => carry_out(client, effect),
            }
        }
        if to_mpv.is_none() {
            break;
        }
        let deadline = playback.deadline().map(|deadline| started + deadline);
        let [terminate, interrupt] = &mut *stops;
        tokio::select! {
            _ = terminate.recv() => playback.stop(now()),
            _ = interrupt.recv() => playback.stop(now()),
            Some(event) = events.recv() => match event {
                Event::Connected => eprintln!("{connected}"),
                Event::Message(message) => playback.message(now(), &message),
                _ => {}
            },
            Some(from) = from_mpv.recv() => match from {
                FromMpv::Opened(half) => {
                    playback.opened(now());
                    let (_, none) = mpsc::unbounded_channel();
                    writer = Some(tokio::spawn(socket::write(half, std::mem::replace(&mut lines, none))));
                }
                FromMpv::Line(line) => playback.line(now(), &line),
                FromMpv::Closed(error) => {
                    if let Some(error) = error {
                        eprintln!("command: reading mpv's socket: {error}");
                    }
                    playback.closed(now());
                }
            },
            () = tokio::time::sleep_until(deadline.unwrap_or(started)), if deadline.is_some() => {
                playback.tick(now());
            }
        }
    }
    if let Some(writer) = writer {
        let _ = tokio::time::timeout(LAST_LINE, writer).await;
    }
}

fn carry_out(client: &Client, effect: Effect) {
    let refused = match effect {
        Effect::Event { topic, payload } => client.event(&topic, payload).map_err(|e| (topic, e)),
        Effect::State { topic, payload } => client.state(&topic, payload).map_err(|e| (topic, e)),
        Effect::Record { topic, payload } => (client.try_record(&topic, payload))
            .map(drop)
            .map_err(|e| (topic, e)),
        Effect::Log(line) => {
            logline::write(&line);
            Ok(())
        }
        Effect::Mpv(_) | Effect::Done => Ok(()),
    };
    if let Err((topic, error)) = refused {
        eprintln!("command: publishing on {topic}: {error}");
    }
}
