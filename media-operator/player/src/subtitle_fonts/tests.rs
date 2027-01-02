use std::fs;
use std::path::{Path, PathBuf};

use serde::Deserialize;
use sha2::{Digest, Sha256};
use tempfile::TempDir;

use super::{Font, Reach, STACKED, WHOLE, checksum, fit};

fn house() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../../brand/fonts/NotoSans-Regular.ttf")
}

/// Writes the house font with another box.
fn write_font(folder: &Path, name: &str, ascent: f64, descent: f64) {
    let mut font = Font::parse(fs::read(house()).unwrap()).unwrap();
    font.set_reach(Reach { ascent, descent });
    fs::write(folder.join(name), font.data).unwrap();
}

fn write_stacked(folder: &Path) {
    for name in STACKED {
        write_font(folder, name, 1.6, 1.2);
    }
}

fn digest(path: PathBuf) -> String {
    fs::read(path).map_or(String::new(), |data| {
        Sha256::digest(data)
            .iter()
            .map(|byte| format!("{byte:02x}"))
            .collect()
    })
}

/// A font of testdata/fonts.json: the box of the house font that makes it, and the SHA-256 of
/// the font and of its copy, which is empty for a font that has none.
#[derive(Deserialize)]
struct Recorded {
    name: String,
    ascent: f64,
    descent: f64,
    source: String,
    copy: String,
}

#[test]
fn each_copy_has_the_recorded_bytes() {
    let recorded: Vec<Recorded> =
        serde_json::from_str(include_str!("../../testdata/fonts.json")).unwrap();
    let (fonts, copies) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    for font in &recorded {
        write_font(fonts.path(), &font.name, font.ascent, font.descent);
    }
    fit(&house(), fonts.path(), copies.path()).unwrap();
    for font in recorded {
        assert_eq!(
            digest(fonts.path().join(&font.name)),
            font.source,
            "the font {}",
            font.name
        );
        assert_eq!(
            digest(copies.path().join(&font.name)),
            font.copy,
            "the copy of {}",
            font.name
        );
    }
}

#[test]
fn a_collection_of_fonts_has_no_copy() {
    let (fonts, copies) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    write_stacked(fonts.path());
    fs::write(
        fonts.path().join("NotoSansCJK-Regular.ttc"),
        b"ttcf\x00\x02\x00\x00",
    )
    .unwrap();
    fit(&house(), fonts.path(), copies.path()).unwrap();
    assert_eq!(fs::read_dir(copies.path()).unwrap().count(), STACKED.len());
}

#[test]
fn a_missing_font_of_a_stacked_script_is_an_error() {
    let fonts = TempDir::new().unwrap();
    let error = fit(&house(), fonts.path(), fonts.path()).unwrap_err();
    assert!(error.contains(STACKED[0]), "{error}");
}

#[test]
fn a_file_that_is_no_font_is_an_error() {
    let (fonts, copies) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    write_stacked(fonts.path());
    fs::write(fonts.path().join("broken.ttf"), b"text").unwrap();
    let error = fit(&house(), fonts.path(), copies.path()).unwrap_err();
    assert!(error.contains("broken.ttf"), "{error}");
}

#[test]
fn the_checksums_of_a_copy_are_right() {
    let mut font = Font::parse(fs::read(house()).unwrap()).unwrap();
    font.set_reach(Reach {
        ascent: 1.4,
        descent: 0.51,
    });
    assert_eq!(checksum(&font.data), WHOLE);
    let at = font.os2_checksum;
    assert_eq!(
        font.data[at..at + 4],
        checksum(&font.data[font.os2.clone()]).to_be_bytes()
    );
}

#[test]
fn data_that_ends_too_early_is_an_error() {
    let whole = fs::read(house()).unwrap();
    let no_tables = [&[0, 1, 0, 0][..], &[0; 8]].concat();
    for data in [
        &[][..],
        &whole[..40],
        &whole[..2000],
        &no_tables,
        b"this is not a font",
    ] {
        assert!(Font::parse(data.to_vec()).is_err(), "{} bytes", data.len());
    }
}
