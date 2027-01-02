//! What the operator writes into the environment of the two modes.

use std::sync::Arc;

use mqtt_client::Options;
use progress::{PlaybackTopics, Topics};

use super::api::Api;
use super::outbound::Outbound;
use crate::Program;
use crate::http::Agent;

pub struct Settings {
    pub namespace: String,
    /// The address of Jellyfin.
    pub address: String,
    key: String,
    broker: String,
    catalog: String,
    pub topics: Topics,
    pub playback: PlaybackTopics,
    /// The addresses for the webhook server, which takes the first one that the machine has.
    pub listen: Vec<String>,
}

impl Settings {
    pub fn read(program: &Program) -> Result<Self, String> {
        let environment = &program.environment;
        let or = |name: &str, default: &str| match environment.text(name) {
            "" => default.to_string(),
            value => value.to_string(),
        };
        let namespace = environment.text("LIBRARY_NAMESPACE").to_string();
        let media = or("LIBRARY_MEDIA_TOPIC_BASE", "liken/media");
        Ok(Settings {
            address: environment
                .required("LIBRARY_JELLYFIN_URL", "the address of Jellyfin")?
                .to_string(),
            key: environment.text("LIBRARY_JELLYFIN_API_KEY").to_string(),
            broker: environment
                .required("LIBRARY_BUS_ADDRESS", "the address of the broker")?
                .to_string(),
            catalog: environment.text("LIBRARY_CATALOG_NAME").to_string(),
            topics: Topics::new(or("LIBRARY_TOPIC_BASE", "liken/library"), &namespace),
            playback: PlaybackTopics::new(&media, &namespace),
            // An address without a host is every address of the pod. A kernel without IPv6 has only
            // the second one.
            listen: match or("LIBRARY_JELLYFIN_LISTEN", ":8080") {
                port if port.starts_with(':') => {
                    vec![format!("[::]{port}"), format!("0.0.0.0{port}")]
                }
                address => vec![address],
            },
            namespace,
        })
    }

    /// Returns the client of the server.
    pub fn outbound(&self, program: &Program) -> Arc<Outbound> {
        let api = Api::new(&self.address, &self.key, Arc::new(Agent::new()));
        let versions = progress_clock::Clock::default();
        Arc::new(Outbound::new(
            api,
            program.clock.clone(),
            program.log.clone(),
            versions,
        ))
    }

    /// Returns the connection to the broker for one mode.
    pub fn bus(&self, mode: &str, program: &Program) -> Result<Options, String> {
        let client = mqtt_client::client_id(mode, &self.namespace, &self.catalog);
        let log = program.log.clone();
        let options = Options::new(&self.broker, client).map_err(|error| error.to_string())?;
        Ok(options.log(move |line| log.line(line)))
    }
}
