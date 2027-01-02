//! The settings of the program, from its environment.

use crate::conversion::Graph;
use crate::log;
use podtls::service_account_uri;
use std::path::PathBuf;

/// What the manifest or a person chose.
#[derive(Clone, Debug)]
pub struct Settings {
    /// Where the captures are, with mutual TLS.
    pub captures: String,
    /// Where the metrics and the probes are, over plain HTTP.
    pub metrics: Option<String>,
    /// The URI in the certificate of display-api, the only client.
    pub caller: String,
    /// The Wayland socket that the layout module opens for this program alone.
    pub socket: PathBuf,
    /// The key and the leaf of this pod.
    pub credentials: PathBuf,
    /// The CAs of the signer.
    pub trust: PathBuf,
    /// How many captures one output can have at the same time.
    pub per_output: usize,
    /// The graph that a person chose in place of the test of the GPU.
    pub conversion: Option<Graph>,
    /// The program that encodes.
    pub ffmpeg: PathBuf,
    /// The directory with the render node.
    pub devices: PathBuf,
}

impl Settings {
    /// Reads the settings. A variable that is empty counts as absent, except for METRICS_ADDR,
    /// where it turns the listener off.
    pub fn read(variable: impl Fn(&str) -> Option<String>) -> Self {
        let or = |name: &str, otherwise: &str| {
            variable(name)
                .filter(|value| !value.is_empty())
                .unwrap_or_else(|| otherwise.to_string())
        };
        let metrics = variable("METRICS_ADDR").unwrap_or_else(|| ":9200".to_string());
        let namespace = or("POD_NAMESPACE", "liken-system");
        Settings {
            captures: or("CAPTURE_ADDR", ":9201"),
            metrics: Some(metrics).filter(|address| !address.is_empty()),
            caller: service_account_uri("display.liken.sh", &namespace, "display-api"),
            socket: or("CAPTURE_SOCKET", "/var/run/display-capture/wayland-capture").into(),
            credentials: or(
                "CAPTURE_CREDENTIALS",
                "/var/run/secrets/display.liken.sh/credentials.pem",
            )
            .into(),
            trust: or(
                "CAPTURE_TRUST",
                "/var/run/secrets/display.liken.sh/trust.pem",
            )
            .into(),
            per_output: or("CAPTURE_PER_OUTPUT", "1")
                .parse()
                .ok()
                .filter(|limit| *limit > 0)
                .unwrap_or(1),
            conversion: conversion(&or("CAPTURE_CONVERSION", "")),
            ffmpeg: or("CAPTURE_FFMPEG", "/usr/bin/ffmpeg").into(),
            devices: "/dev/dri".into(),
        }
    }
}

fn conversion(name: &str) -> Option<Graph> {
    match name {
        "" => None,
        "software" => Some(Graph::Software),
        "vaapi" => Some(Graph::Vaapi),
        other => {
            log::line(&format!(
                "display-capture: CAPTURE_CONVERSION is {other}, which is not vaapi or software, \
                 so this node tests its GPU"
            ));
            None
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
        assert_eq!(settings.metrics.as_deref(), Some(":9200"));
        assert_eq!(
            settings.caller,
            "spiffe://display.liken.sh/ns/liken-system/sa/display-api"
        );
        assert_eq!(settings.per_output, 1);
        assert_eq!(settings.conversion, None);
    }

    #[test]
    fn a_variable_replaces_a_setting() {
        let settings = read(&[
            ("METRICS_ADDR", ""),
            ("POD_NAMESPACE", "kiosk"),
            ("CAPTURE_SOCKET", "/run/capture"),
            ("CAPTURE_PER_OUTPUT", "2"),
            ("CAPTURE_CONVERSION", "software"),
        ]);
        assert_eq!(settings.metrics, None);
        assert_eq!(
            settings.caller,
            "spiffe://display.liken.sh/ns/kiosk/sa/display-api"
        );
        assert_eq!(settings.socket, PathBuf::from("/run/capture"));
        assert_eq!(settings.per_output, 2);
        assert_eq!(settings.conversion, Some(Graph::Software));
    }

    #[test]
    fn a_limit_that_is_no_positive_number_is_one() {
        for limit in ["", "0", "-1", "many"] {
            assert_eq!(read(&[("CAPTURE_PER_OUTPUT", limit)]).per_output, 1);
        }
    }

    #[test]
    fn a_conversion_is_one_of_two() {
        for (name, graph) in [
            ("vaapi", Some(Graph::Vaapi)),
            ("software", Some(Graph::Software)),
            ("", None),
            ("vulkan", None),
        ] {
            assert_eq!(read(&[("CAPTURE_CONVERSION", name)]).conversion, graph);
        }
    }
}
