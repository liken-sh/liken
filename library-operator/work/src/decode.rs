//! The render node that decodes a video, where the pod holds one.

use std::path::{Path, PathBuf};

/// The folder that the kernel puts the render nodes of a GPU in.
pub const DEVICES: &str = "/dev/dri";

/// The first render node of a folder, and none on a pod without a claim of a GPU, which decodes
/// in software.
pub fn render_node(devices: &Path) -> Option<PathBuf> {
    let mut nodes: Vec<_> = std::fs::read_dir(devices)
        .ok()?
        .filter_map(Result::ok)
        .filter(|entry| entry.file_name().as_encoded_bytes().starts_with(b"renderD"))
        .map(|entry| entry.path())
        .collect();
    nodes.sort();
    nodes.into_iter().next()
}

/// What a log line says about the decoder.
pub fn decoder(node: Option<&Path>) -> String {
    match node {
        Some(node) => format!("decoding on {}", node.display()),
        None => "decoding in software".into(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_first_render_node_decodes_and_without_one_the_cpu_does() {
        let devices = tempfile::tempdir().unwrap();
        assert_eq!(render_node(devices.path()), None);
        assert_eq!(render_node(&devices.path().join("gone")), None);
        for name in ["card0", "renderD129", "renderD128"] {
            std::fs::write(devices.path().join(name), "").unwrap();
        }

        let node = render_node(devices.path());

        assert_eq!(node, Some(devices.path().join("renderD128")));
        assert_eq!(
            decoder(Some(Path::new("/dev/dri/renderD128"))),
            "decoding on /dev/dri/renderD128"
        );
        assert_eq!(decoder(None), "decoding in software");
    }
}
