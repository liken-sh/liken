//! Where a node converts the pixels of a clip.

use crate::log;
use crate::tail::Tail;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::time::Duration;
use tokio::process::Command;
use tokio::sync::OnceCell;
use tokio::time::timeout;

/// How long the test of the GPU can take. It converts one small frame, so a driver that takes
/// longer doesn't answer.
const TEST_TIMEOUT: Duration = Duration::from_secs(20);

/// The filters that make nv12 of a frame.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Graph {
    /// scale_vaapi, on the GPU.
    Vaapi,
    /// On the CPU, for a driver with no post-processing. The iHD driver on Apollo Lake encodes
    /// H.264 and has none.
    Software,
}

impl Graph {
    /// The name in the metrics and in what the server says of a screen.
    pub fn name(self) -> &'static str {
        match self {
            Graph::Vaapi => "vaapi",
            Graph::Software => "software",
        }
    }
}

/// The graph of this node. The first request that needs it finds it out, and then it stays, because
/// a graph that the driver can't build fails in the same way for each request.
#[derive(Debug)]
pub struct Conversion {
    chosen: Option<Graph>,
    /// The render node, or nothing when the container has none.
    pub device: Option<String>,
    ffmpeg: PathBuf,
    found: OnceCell<Graph>,
}

impl Conversion {
    /// The conversion on a node, with the graph that a person chose, if any.
    pub fn new(chosen: Option<Graph>, devices: &Path, ffmpeg: &Path) -> Self {
        Conversion {
            chosen,
            device: render_node(devices),
            ffmpeg: ffmpeg.to_path_buf(),
            found: OnceCell::new(),
        }
    }

    /// The graph, if it is known already.
    pub fn known(&self) -> Option<Graph> {
        self.found.get().copied()
    }

    /// The graph. Several requests at the same time wait for one test.
    pub async fn graph(&self) -> Graph {
        *self.found.get_or_init(|| self.find()).await
    }

    async fn find(&self) -> Graph {
        if let Some(graph) = self.chosen {
            let name = graph.name();
            log::line(&format!(
                "display-capture: CAPTURE_CONVERSION is set, so this node converts with {name}"
            ));
            return graph;
        }
        let Some(device) = &self.device else {
            log::line("display-capture: no render node, so this node converts on the CPU");
            return Graph::Software;
        };
        match self.test(device).await {
            Ok(()) => {
                log::line(&format!(
                    "display-capture: {device} converts in scale_vaapi"
                ));
                Graph::Vaapi
            }
            Err(why) => {
                log::line(&format!(
                    "display-capture: {device} has no VA-API post-processing, so this node converts on the CPU: {why}"
                ));
                Graph::Software
            }
        }
    }

    /// Converts one frame of ffmpeg's own.
    async fn test(&self, device: &str) -> Result<(), String> {
        let device = format!("vaapi=gpu:{device}");
        let run = Command::new(&self.ffmpeg)
            .args(["-hide_banner", "-nostdin", "-f", "lavfi"])
            .args(["-i", "color=size=64x64:duration=0.1:rate=5"])
            .args(["-init_hw_device", &device, "-filter_hw_device", "gpu"])
            .args(["-vf", "hwupload,scale_vaapi=format=nv12"])
            .args(["-c:v", "h264_vaapi", "-f", "null", "-"])
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .kill_on_drop(true)
            .output();
        let seconds = TEST_TIMEOUT.as_secs();
        let output = timeout(TEST_TIMEOUT, run)
            .await
            .map_err(|_| format!("the test of the GPU took more than {seconds} seconds"))?
            .map_err(|error| format!("starting {}: {error}", self.ffmpeg.display()))?;
        if output.status.success() {
            return Ok(());
        }
        let mut tail = Tail::default();
        tail.add(&output.stderr);
        Err(format!("{}: {}", output.status, tail.cause()))
    }
}

/// The render node with the lowest number. The kernel can number them in another way after a
/// restart, so the program reads the directory.
fn render_node(devices: &Path) -> Option<String> {
    let names = std::fs::read_dir(devices).ok()?;
    let names = names.filter_map(|entry| entry.ok()?.file_name().into_string().ok());
    let first = names.filter(|name| name.starts_with("renderD")).min()?;
    Some(devices.join(first).to_string_lossy().into_owned())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::os::unix::fs::PermissionsExt;
    use tempfile::{TempDir, tempdir};

    /// A node with a render node, whose ffmpeg is a script.
    fn node(script: &str) -> TempDir {
        let node = tempdir().expect("making a directory");
        for name in ["card1", "renderD129", "renderD128"] {
            fs::write(node.path().join(name), "").expect("writing");
        }
        let ffmpeg = node.path().join("ffmpeg");
        fs::write(&ffmpeg, format!("#!/bin/sh\n{script}\n")).expect("writing");
        fs::set_permissions(&ffmpeg, fs::Permissions::from_mode(0o755)).expect("writing");
        node
    }

    fn on(node: &TempDir, chosen: Option<Graph>) -> Conversion {
        Conversion::new(chosen, node.path(), &node.path().join("ffmpeg"))
    }

    #[tokio::test]
    async fn the_graph_is_the_chosen_one_or_what_the_driver_can() {
        let can = "test \"$8\" = vaapi=gpu:${0%/*}/renderD128 || exit 7";
        let can_not = "echo 'the requested VAProfile is not supported' >&2; exit 251";
        for (script, chosen, want) in [
            (can, None, Graph::Vaapi),
            (can_not, None, Graph::Software),
            (can, Some(Graph::Software), Graph::Software),
            (can_not, Some(Graph::Vaapi), Graph::Vaapi),
        ] {
            let node = node(script);
            let conversion = on(&node, chosen);
            assert_eq!(conversion.known(), None);
            assert_eq!(conversion.graph().await, want, "{script} with {chosen:?}");
            assert_eq!(conversion.known(), Some(want));
        }
    }

    #[tokio::test]
    async fn the_driver_is_asked_once() {
        let node = node("echo run >> \"${0%/*}/runs\"");
        let conversion = on(&node, None);
        tokio::join!(conversion.graph(), conversion.graph());
        conversion.graph().await;
        let runs = fs::read_to_string(node.path().join("runs")).expect("reading");
        assert_eq!(runs, "run\n");
    }

    #[tokio::test]
    async fn a_node_with_no_render_node_converts_on_the_cpu() {
        let empty = tempdir().expect("making a directory");
        let conversion = on(&empty, None);
        assert_eq!(conversion.device, None);
        assert_eq!(conversion.graph().await, Graph::Software);
    }

    #[tokio::test]
    async fn a_program_that_does_not_start_means_the_cpu() {
        let node = node("");
        let conversion = Conversion::new(None, node.path(), Path::new("/nonexistent/ffmpeg"));
        assert_eq!(conversion.graph().await, Graph::Software);
    }
}
