//! The nodes of the keyboards under `/dev/input`.
//!
//! A person can type a password on this keyboard. With a mask, the kernel gives this program
//! the space bar, the shift keys, the keys that do something on the page that is open, and no
//! other key.

use std::io;
use std::path::Path;

use evdev::{Codes, DIRECTORY, Device, Events, Kind};

use super::Node;
use crate::keys::{LEFT_SHIFT, RIGHT_SHIFT, SPACE_BAR};

/// Opens each input node that has a space bar. The kernel can take a while for it, because it
/// wakes a USB device that sleeps, so it happens on another thread.
pub async fn open() -> Vec<Box<dyn Node>> {
    // It fails only when the program ends.
    tokio::task::spawn_blocking(open_all)
        .await
        .unwrap_or_default()
}

fn open_all() -> Vec<Box<dyn Node>> {
    evdev::paths(Path::new(DIRECTORY))
        .iter()
        .filter_map(|path| open_keyboard(path).ok()?)
        .map(|keyboard| Box::new(keyboard) as Box<dyn Node>)
        .collect()
}

/// Returns `None` for a node without a space bar.
fn open_keyboard(path: &Path) -> io::Result<Option<Events>> {
    let node = Device::open(path)?;
    if !node.codes(Kind::Keys)?.has(SPACE_BAR) {
        return Ok(None);
    }
    // Without the masks the program still ignores every other key, so a kernel that refuses
    // them is no reason to give up.
    let _ = node.allow(Kind::Types, &Codes::from_iter([Kind::Keys.number()]));
    let _ = node.allow(Kind::Keys, &mask(&[]));
    Ok(Some(node.events()?))
}

impl Node for Events {
    fn allow(&self, codes: &[u16]) -> io::Result<()> {
        self.device().allow(Kind::Keys, &mask(codes))
    }
}

/// Returns the keys that the kernel sends. A mask replaces the one before it, so each has the
/// space bar. The shift keys are always there too: somebody can hold one while the page
/// changes, and the kernel doesn't send a key again that it held back.
#[must_use]
pub fn mask(codes: &[u16]) -> Codes {
    let always = [SPACE_BAR, LEFT_SHIFT, RIGHT_SHIFT];
    always.into_iter().chain(codes.iter().copied()).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The kernel knows the keys only of an input node, so neither of these is a keyboard.
    #[test]
    fn a_file_that_is_no_keyboard() {
        let missing = open_keyboard(Path::new("/dev/input/nothing")).unwrap_err();
        assert_eq!(missing.kind(), io::ErrorKind::NotFound);
        assert!(open_keyboard(Path::new("/dev/null")).is_err());
    }
}
