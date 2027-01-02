use std::path::{Path, PathBuf};

use serde::Deserialize;
use sha2::{Digest, Sha256};

use super::*;
use crate::opaque::hexadecimal;

fn recorded() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata/color")
}

/// What `record_color_test.go` wrote of the tiles beside it.
#[derive(Deserialize)]
struct Answer {
    tiles: String,
    sheets: Vec<SheetAnswer>,
    pictures: i64,
    colorless: i64,
    error: String,
}

#[derive(Deserialize, Debug, PartialEq, Default)]
struct SheetAnswer {
    name: String,
    width: usize,
    height: usize,
    colors: String,
    samples: String,
    error: String,
}

fn answers() -> Vec<Answer> {
    let answers = fs::read(recorded().with_extension("json")).unwrap();
    serde_json::from_slice(&answers).unwrap()
}

fn measured(directory: &Path) -> Result<Measured, String> {
    let (ending, _end) = Ending::by_hand().unwrap();
    measure(directory, &ending).map_err(|why| why.to_string())
}

/// The hash of every sample, for every component and pixel.
fn samples_of(sheet: &Picture) -> String {
    let planes = if sheet.colors == jpeg::Colors::Gray {
        1
    } else {
        3
    };
    let mut samples = Vec::new();
    for plane in 0..planes {
        for y in 0..sheet.height {
            samples.extend((0..sheet.width).map(|x| sheet.sample(plane, x, y)));
        }
    }
    hexadecimal(&Sha256::digest(samples))
}

fn sheet_answer(name: &str, path: &Path) -> SheetAnswer {
    let name = name.to_string();
    match open(path) {
        Ok(sheet) => SheetAnswer {
            name,
            width: sheet.width,
            height: sheet.height,
            colors: format!("{:?}", sheet.colors),
            samples: samples_of(&sheet),
            error: String::new(),
        },
        Err(why) => SheetAnswer {
            name,
            error: why.to_string(),
            ..SheetAnswer::default()
        },
    }
}

#[test]
fn each_recorded_sheet_has_the_recorded_samples() {
    for answer in answers() {
        let layout = narrowest(&recorded().join(&answer.tiles)).unwrap();
        for sheet in answer.sheets {
            let found = sheet_answer(&sheet.name, &layout.folder.join(&sheet.name));
            assert_eq!(found, sheet, "{}", answer.tiles);
        }
    }
}

/// One byte of a recorded sheet, and what the decoder says of the sheet with it.
#[derive(Deserialize)]
struct Fault {
    sheet: String,
    at: usize,
    byte: u8,
    error: String,
}

#[test]
fn each_recorded_fault_has_the_recorded_error() {
    let faults = fs::read(recorded().with_file_name("color-faults.json")).unwrap();
    let faults: Vec<Fault> = serde_json::from_slice(&faults).unwrap();
    let changed = tempfile::NamedTempFile::new().unwrap();
    for Fault {
        sheet,
        at,
        byte,
        error,
    } in faults
    {
        let mut bytes = fs::read(recorded().join(&sheet)).unwrap();
        bytes[at] = byte;
        fs::write(changed.path(), bytes).unwrap();
        let said = open(changed.path()).err().map(|why| why.to_string());
        assert_eq!(said, Some(error), "{sheet} with {byte:#x} at {at}");
    }
}

#[test]
fn the_recorded_tiles_have_the_recorded_colors() {
    for answer in answers() {
        let expected = match answer.error.as_str() {
            "" => Ok(Measured {
                pictures: answer.pictures,
                colorless: answer.colorless,
            }),
            error => Err(error.to_string()),
        };
        assert_eq!(
            measured(&recorded().join(&answer.tiles)),
            expected,
            "{}",
            answer.tiles
        );
    }
}

#[test]
fn the_narrowest_layout_is_measured() {
    let tiles = tempfile::tempdir().unwrap();
    for folder in ["320 - 10x10", "80 - 3x3", "notes", "0 - 3x3", "70 - 3"] {
        fs::create_dir(tiles.path().join(folder)).unwrap();
    }
    fs::write(tiles.path().join("60 - 3x3"), "no folder").unwrap();
    let layout = narrowest(tiles.path()).unwrap();
    assert_eq!((layout.width, layout.columns, layout.rows), (80, 3, 3));
}

#[test]
fn the_sheets_are_in_the_order_of_their_numbers() {
    let folder = tempfile::tempdir().unwrap();
    for name in ["10.jpg", "9.jpg", "cover.jpg", "1.png", "0.jpg"] {
        fs::write(folder.path().join(name), "").unwrap();
    }
    fs::create_dir(folder.path().join("2.jpg")).unwrap();
    assert_eq!(
        sheets_in(folder.path()).unwrap(),
        ["0.jpg", "9.jpg", "10.jpg"]
    );
}

#[test]
fn tiles_without_a_sheet_are_an_error() {
    let tiles = tempfile::tempdir().unwrap();
    let missing = measured(&tiles.path().join("film.trickplay")).unwrap_err();
    assert!(missing.contains("No such file"), "{missing}");
    assert!(measured(tiles.path()).is_err());
    fs::create_dir(tiles.path().join("80 - 3x3")).unwrap();
    assert_eq!(
        measured(tiles.path()).unwrap_err(),
        "the tile directory has no sheets"
    );
}

#[test]
fn an_ending_program_measures_nothing() {
    let (ending, end) = Ending::by_hand().unwrap();
    drop(end);
    let found = measure(&recorded().join("color.trickplay"), &ending);
    assert!(matches!(found, Err(Unmeasured::Ended(_))), "{found:?}");
}

/// The first bytes of a JPEG in color, up to the end of its frame header.
fn header(frame: u8, width: u16, height: u16, components: u8) -> Vec<u8> {
    let mut header = vec![0xff, 0xd8, 0xff, frame, 0, 17, 8];
    header.extend(height.to_be_bytes());
    header.extend(width.to_be_bytes());
    header.extend([components, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0]);
    header
}

/// The file is the header alone, so the end of the file says that the decoder ran.
#[test]
fn a_sheet_that_would_not_fit_is_refused_before_it_is_decoded() {
    let file = tempfile::NamedTempFile::new().unwrap();
    let why = |header: Vec<u8>| {
        fs::write(file.path(), header).unwrap();
        open(file.path()).err().unwrap().to_string()
    };
    let costly = "the sheet is a progressive JPEG or one in four inks";
    let large = "the sheet is larger than any tile layout";
    assert_eq!(
        why(header(BASELINE, 65500, 65500, 3)),
        format!("{large}: 65500x65500 pixels")
    );
    assert_eq!(
        why(header(BASELINE, 3200, 3201, 3)),
        format!("{large}: 3200x3201 pixels")
    );
    assert_eq!(why(header(PROGRESSIVE, 960, 540, 3)), costly);
    assert_eq!(why(header(BASELINE, 960, 540, 4)), costly);
    assert_eq!(why(header(BASELINE, 3200, 3200, 3)), "unexpected EOF");
}
