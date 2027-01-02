//! The presentation block of each item of the Play, which the operator writes into
//! the pod. The display draws it. This program reads only the two fields that say
//! that an item is music, and that it is an album.

use serde::Deserialize;
use serde_json::value::RawValue;

/// A JSON array with one block for each item, in the order of the playlist.
pub const VARIABLE: &str = "MEDIA_PRESENTATIONS";

#[derive(Debug, Default, Deserialize)]
struct Kind {
    r#type: Option<String>,
    hint: Option<String>,
}

/// A value that is empty or is not a JSON array gives no blocks, and then each item has
/// the metadata of its own file.
pub fn parse(value: &[u8]) -> Vec<Box<RawValue>> {
    serde_json::from_slice(value).unwrap_or_default()
}

/// Whether the block makes the item music.
pub fn is_music(block: Option<&RawValue>) -> bool {
    kind(block).r#type.as_deref() == Some("music")
}

/// Whether the block makes the item an album, which is a folder of tracks. An item
/// of the type music without the hint is one track.
pub fn is_album(block: Option<&RawValue>) -> bool {
    is_music(block) && kind(block).hint.as_deref() == Some("album")
}

fn kind(block: Option<&RawValue>) -> Kind {
    block
        .and_then(|block| serde_json::from_str(block.get()).ok())
        .unwrap_or_default()
}
