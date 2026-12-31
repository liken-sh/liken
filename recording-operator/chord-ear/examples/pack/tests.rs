use std::io::{Cursor, Write};

use zip::write::SimpleFileOptions;

use super::*;

/// The small net of the crate's tests as arrays.
fn small() -> BTreeMap<String, Array> {
    let body = std::fs::read("testdata/net/chords.safetensors").unwrap();
    let (length, rest) = body.split_first_chunk().unwrap();
    let (header, data) = rest.split_at(u64::from_le_bytes(*length) as usize);
    let header: BTreeMap<String, Value> = serde_json::from_slice(header).unwrap();
    let array = |about: &Value| {
        let list =
            |field: &str| serde_json::from_value::<Vec<usize>>(about[field].clone()).unwrap();
        let offsets = list("data_offsets");
        Array {
            kind: "F32",
            shape: list("shape"),
            numbers: data[offsets[0]..offsets[1]].to_vec(),
        }
    };
    header
        .iter()
        .map(|(name, about)| (name.clone(), array(about)))
        .collect()
}

/// Writes the small net as NumPy would. `change` can edit the header of an array.
fn numpy_file(directory: &Path, change: impl Fn(&str, String) -> String) -> String {
    let mut archive = zip::ZipWriter::new(Cursor::new(Vec::new()));
    let mut add = |name: &str, shape: &[usize], numbers: &[u8]| {
        archive
            .start_file(format!("{name}.npy"), SimpleFileOptions::default())
            .unwrap();
        let sizes = shape
            .iter()
            .map(ToString::to_string)
            .collect::<Vec<_>>()
            .join(", ");
        let sizes = if shape.len() == 1 { sizes + "," } else { sizes };
        let header = change(
            name,
            format!("{{'descr': '<f4', 'fortran_order': False, 'shape': ({sizes}), }}\n"),
        );
        let length = (header.len() as u16).to_le_bytes();
        archive
            .write_all(
                &[
                    b"\x93NUMPY\x01\x00",
                    &length[..],
                    header.as_bytes(),
                    numbers,
                ]
                .concat(),
            )
            .unwrap();
    };
    for (name, mut array) in small() {
        if name.starts_with("conv") {
            add(
                &format!("audio_feature_block.{name}"),
                &array.shape,
                &array.numbers,
            );
            continue;
        }
        if name.starts_with("final_fc1.") {
            // The net of the paper has more answers than the chord finder uses.
            array
                .numbers
                .extend_from_within(..27 * array.numbers.len() / array.shape[0]);
            array.shape[0] += 27;
        }
        add(&name, &array.shape, &array.numbers);
    }
    add("condition_linear.bias", &[1], &[0; 4]);
    let path = directory.join("weights.npz");
    std::fs::write(&path, archive.finish().unwrap().into_inner()).unwrap();
    path.display().to_string()
}

fn unchanged(_: &str, header: String) -> String {
    header
}

fn pack(
    flags: &[&str],
    change: impl Fn(&str, String) -> String,
) -> (tempfile::TempDir, Result<String, String>) {
    let directory = tempfile::tempdir().unwrap();
    let weights = numpy_file(directory.path(), change);
    let out = directory.path().join("image").display().to_string();
    let arguments: Vec<String> = flags
        .iter()
        .map(ToString::to_string)
        .chain([weights, out])
        .collect();
    let said = run(&arguments);
    (directory, said)
}

const GOOD: [&str; 6] = [
    "-name",
    "made-up",
    "-license",
    "Cargo.toml",
    "-notice",
    "rust-toolchain.toml",
];

#[test]
fn it_packs_what_the_chord_finder_reads() {
    let (directory, said) = pack(
        &[&GOOD[..], &["-sure", r#"{"root": 0.8}"#]].concat(),
        unchanged,
    );
    assert!(said.unwrap().contains("has the model made-up"));
    let read = |name: &str| std::fs::read(directory.path().join("image").join(name)).unwrap();
    assert!(
        String::from_utf8(read("model.json"))
            .unwrap()
            .contains(r#""root": 0.8"#)
    );
    assert_eq!(read("LICENSE"), std::fs::read("Cargo.toml").unwrap());
    assert_eq!(
        read("NOTICE"),
        std::fs::read("rust-toolchain.toml").unwrap()
    );
    assert!(
        read(WEIGHTS_FILE) == safetensors(&small()),
        "the weights are others"
    );
}

#[track_caller]
fn refuses(flags: &[&str], change: impl Fn(&str, String) -> String, want: &str) {
    let err = pack(flags, change).1.unwrap_err();
    assert!(
        err.contains(want),
        "got the error {err:?}, want one with {want:?}"
    );
}

#[test]
fn it_wants_all_that_an_image_needs() {
    refuses(
        &["-name", "a", "-notice", "Cargo.toml"],
        unchanged,
        "want -license",
    );
    refuses(
        &GOOD[2..],
        unchanged,
        "can't use the result: model.json: name is empty",
    );
    refuses(&["-other", "a"], unchanged, "-other");
    refuses(&["-hop", "many"], unchanged, "-hop is \"many\"");
    refuses(
        &["-name", "a", "-license", "Cargo.toml", "-notice", "gone"],
        unchanged,
        "gone: No such file",
    );
}

#[test]
fn it_refuses_arrays_that_the_chord_finder_cannot_use() {
    let replaced = |array: &'static str, from: &'static str, to: &'static str| {
        move |name: &str, header: String| {
            if name.ends_with(array) {
                header.replace(from, to)
            } else {
                header
            }
        }
    };
    refuses(
        &GOOD,
        replaced("conv1a.bias", "<f4", "<f8"),
        "conv1a.bias.npy: has the header",
    );
    refuses(
        &GOOD,
        replaced("conv1a.bias", "(2,)", "(3,)"),
        "has 8 bytes of numbers, want 12",
    );
    let other = replaced("conv1a.weight", "(2, 1, 3, 3)", "(1, 2, 3, 3)");
    refuses(
        &GOOD,
        other,
        "can't use the result: chords.safetensors: conv1a.weight has the shape",
    );
    assert!(numpy::arrays(b"no archive").is_err());
}

#[test]
fn an_array_can_have_halves() {
    let header = "{'descr': '<f2', 'fortran_order': False, 'shape': (2, 1), }\n";
    let body = [
        b"\x93NUMPY\x01\x00",
        &[header.len() as u8, 0][..],
        header.as_bytes(),
        b"\x00\x3c\x00\x40",
    ]
    .concat();
    let want = Array {
        kind: "F16",
        shape: vec![2, 1],
        numbers: b"\x00\x3c\x00\x40".to_vec(),
    };
    assert_eq!(numpy::array(&body), Ok(want));
}

#[test]
fn an_array_that_is_cut_off_is_refused() {
    for body in [
        &b""[..],
        b"\x93NUMPY\x02\x00\x00\x00",
        b"\x93NUMPY\x01\x00\xff\x00{",
    ] {
        assert!(numpy::array(body).is_err(), "{body:?}");
    }
}
