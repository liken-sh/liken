//! The settings of the program, from its environment.

use podtls::service_account_uri;
use std::path::PathBuf;

/// How many taps the node can run at the same time. Each one is a stream in PipeWire and an
/// encoder.
const TAPS: usize = 4;

/// What the manifest or a person chose.
#[derive(Clone, Debug)]
pub struct Settings {
    /// Where the taps are, with mutual TLS.
    pub captures: String,
    /// Where the metrics and the probes are, over plain HTTP.
    pub metrics: String,
    /// The URI in the certificate of audio-api, the only client.
    pub caller: String,
    /// The key and the leaf of this pod.
    pub credentials: PathBuf,
    /// The CAs of the signer.
    pub trust: PathBuf,
    /// How many taps can run at the same time.
    pub taps: usize,
    /// The library that makes an encoder write each byte at once.
    pub stdbuf: PathBuf,
    /// The directories with the encoders.
    pub path: String,
}

impl Settings {
    /// Reads the settings. A variable that is empty counts as absent.
    pub fn read(variable: impl Fn(&str) -> Option<String>) -> Self {
        let or = |name: &str, otherwise: &str| {
            variable(name)
                .filter(|value| !value.is_empty())
                .unwrap_or_else(|| otherwise.to_string())
        };
        let file = |name: &str| format!("/var/run/secrets/audio.liken.sh/api/{name}.pem");
        let namespace = or("POD_NAMESPACE", "liken-system");
        Settings {
            captures: or("CAPTURE_ADDRESS", ":9201"),
            metrics: or("METRICS_ADDRESS", ":9200"),
            caller: service_account_uri("audio.liken.sh", &namespace, "audio-api"),
            credentials: or("CAPTURE_CREDENTIALS_FILE", &file("credentials")).into(),
            trust: or("CAPTURE_TRUST_FILE", &file("ca")).into(),
            taps: or("CAPTURE_TAPS", "")
                .parse()
                .ok()
                .filter(|limit| *limit > 0)
                .unwrap_or(TAPS),
            stdbuf: or("CAPTURE_STDBUF", "/usr/libexec/coreutils/libstdbuf.so").into(),
            path: or("PATH", "/usr/local/bin:/usr/bin:/bin"),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn read(variables: &[(&str, &str)]) -> Settings {
        Settings::read(|name| {
            let found = variables.iter().find(|(given, _)| *given == name);
            found.map(|(_, value)| value.to_string())
        })
    }

    #[test]
    fn without_variables_the_settings_are_those_of_the_manifest() {
        let settings = read(&[]);
        assert_eq!(settings.captures, ":9201");
        assert_eq!(settings.metrics, ":9200");
        assert_eq!(
            settings.caller,
            "spiffe://audio.liken.sh/ns/liken-system/sa/audio-api"
        );
        let credentials = "/var/run/secrets/audio.liken.sh/api/credentials.pem";
        assert_eq!(settings.credentials, PathBuf::from(credentials));
        assert_eq!(
            settings.trust,
            PathBuf::from("/var/run/secrets/audio.liken.sh/api/ca.pem")
        );
    }

    #[test]
    fn a_variable_replaces_a_setting() {
        let settings = read(&[("POD_NAMESPACE", "studio"), ("CAPTURE_TAPS", "8")]);
        assert_eq!(
            settings.caller,
            "spiffe://audio.liken.sh/ns/studio/sa/audio-api"
        );
        assert_eq!(settings.taps, 8);
    }

    #[test]
    fn a_limit_that_is_no_positive_number_is_the_default() {
        for limit in ["", "0", "-1", "many"] {
            assert_eq!(read(&[("CAPTURE_TAPS", limit)]).taps, TAPS);
        }
    }
}
