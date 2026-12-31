use serde_json::json;

use super::*;

const GOOD: &str = r#"{"name": "made-up", "format": "safetensors", "kind": "chords-cqt-1", "file": "chords.safetensors", "sampleRate": 22050, "hop": 512, "norm": "layers", "mix": {"arithmetic": 0.25, "net": 0.2}}"#;

fn good_weights() -> Vec<u8> {
    std::fs::read("testdata/net/chords.safetensors").unwrap()
}

fn read(description: &str, weights: &[u8]) -> Result<Model, String> {
    Model::read(|name, most| match name {
        DESCRIPTION_FILE => Ok(description.into()),
        "chords.safetensors" if weights.len() as u64 > most => {
            Err(format!("{name} has more than {most} bytes"))
        }
        "chords.safetensors" => Ok(weights.to_vec()),
        _ => Err(format!("{name}: no such file")),
    })
}

#[track_caller]
fn refuses(description: &str, weights: &[u8], want: &str) {
    let err = read(description, weights)
        .err()
        .expect("a net that is refused");
    assert!(
        err.contains(want),
        "got the error {err:?}, want one with {want:?}"
    );
    // It goes into the log and into a condition.
    assert!(
        err.len() <= 400 && !err.contains(char::is_control),
        "{err:?}"
    );
}

#[test]
fn a_good_net_is_read() {
    assert_eq!(read(GOOD, &good_weights()).ok().unwrap().name, "made-up");
}

#[test]
fn a_description_that_is_wrong_is_refused() {
    let huge = format!(r#""hop": 1{}"#, "0".repeat(60000));
    for (from, to, want) in [
        ("{", "[", "model.json: "),
        (r#""made-up""#, r#""""#, "model.json: name is empty"),
        (
            r#""made-up""#,
            r#""made\nup""#,
            "model.json: name has a character that nobody can read",
        ),
        (
            r#""safetensors""#,
            r#""onnx""#,
            r#"model.json: format is "onnx", want "safetensors""#,
        ),
        (
            r#""chords-cqt-1""#,
            r#""drums""#,
            r#"model.json: kind is "drums", want "chords-cqt-1""#,
        ),
        (
            "22050",
            "44100",
            "model.json: sampleRate is 44100, want 22050",
        ),
        ("512", "0", "model.json: hop is 0, want 512 or 1024"),
        (r#""hop": 512"#, &huge, "model.json: "),
        (
            r#""layers""#,
            r#""batch""#,
            r#"model.json: norm is "batch", want "layers" or "input""#,
        ),
        (
            r#""net": 0.2"#,
            r#""other": 0.2"#,
            "model.json: mix is {Arithmetic:0.25 Net:0}",
        ),
        (
            r#""net": 0.2"#,
            r#""net": 0"#,
            "model.json: mix is {Arithmetic:0.25 Net:0}",
        ),
        ("0.25", "1e300", "model.json: mix is"),
        ("0.2}}", "0.2}} {}", "model.json: trailing characters"),
        (
            r#""norm""#,
            r#""sure": {"rot": 0.99}, "norm""#,
            r#"model.json: unknown field "rot""#,
        ),
        (
            r#""norm""#,
            r#""sure": {"next": {"rot": 1}}, "norm""#,
            r#"model.json: unknown field "rot""#,
        ),
        (
            r#""net": 0.2"#,
            r#""net": 0.2, "rot": 1"#,
            r#"model.json: unknown field "rot""#,
        ),
        (
            r#""norm""#,
            r#""rot": 1, "norm""#,
            r#"model.json: unknown field "rot""#,
        ),
        (
            r#""norm""#,
            r#""sounds": 2, "norm""#,
            "model.json: sounds is 2",
        ),
        (
            r#""norm""#,
            r#""sure": {"next": {"present": 1.5}}, "norm""#,
            "model.json: sure has",
        ),
        (
            r#""norm""#,
            r#""sure": {"root": -1}, "norm""#,
            "model.json: sure has",
        ),
        (
            r#""norm""#,
            r#""sure": {"next": {"changes": -1}}, "norm""#,
            "model.json: sure has",
        ),
        (r#""chords.safetensors""#, r#""""#, "model.json: file is"),
        (
            r#""chords.safetensors""#,
            r#""../chords.safetensors""#,
            "model.json: file is",
        ),
        (r#""chords.safetensors""#, r#""..""#, "model.json: file is"),
        (
            r#""chords.safetensors""#,
            r#""other.safetensors""#,
            "no such file",
        ),
    ] {
        let description = GOOD.replacen(from, to, 1);
        assert_ne!(description, GOOD);
        refuses(&description, &good_weights(), want);
    }
}

#[test]
fn an_error_has_no_long_piece_of_the_file() {
    refuses(
        &GOOD.replace("made-up", &"x".repeat(200)),
        &[],
        "name is empty or longer than 100 characters",
    );
    let long = format!(r#"{{"name": {}"#, "[".repeat(60000));
    refuses(&long, &[], "model.json: ");
}

type Header = serde_json::Map<String, Value>;

/// Changes the header of the good weights, and leaves the numbers.
fn edited(change: impl FnOnce(&mut Header)) -> Vec<u8> {
    let body = good_weights();
    let (length, rest) = body.split_first_chunk().unwrap();
    let (header, data) = rest.split_at(u64::from_le_bytes(*length) as usize);
    let mut header: Header = serde_json::from_slice(header).unwrap();
    change(&mut header);
    let text = serde_json::to_vec(&header).unwrap();
    [&(text.len() as u64).to_le_bytes(), &text[..], data].concat()
}

fn set(tensor: &str, field: &str, value: Value) -> Vec<u8> {
    edited(|header| header[tensor][field] = value)
}

fn number(value: f32) -> Vec<u8> {
    let mut body = good_weights();
    let header = 8 + u64::from_le_bytes(*body.first_chunk().unwrap()) as usize;
    body[header + 400..header + 404].copy_from_slice(&value.to_le_bytes());
    body
}

fn shorter_back(header: &mut Header) {
    for (name, shape) in [
        ("bias_ih", vec![4]),
        ("bias_hh", vec![4]),
        ("weight_ih", vec![4, 15]),
        ("weight_hh", vec![4, 1]),
    ] {
        let size = 4 * shape.iter().product::<i32>();
        header.insert(
            format!("lstm1.{name}_l0_reverse"),
            json!({"dtype": "F32", "shape": shape, "data_offsets": [0, size]}),
        );
    }
}

#[test]
fn weights_that_are_wrong_are_refused() {
    let good = good_weights();
    for (weights, want) in [
        (Vec::new(), "too short"),
        (vec![0; MOST_WEIGHTS as usize + 1], "has more than"),
        ((1u64 << 63).to_le_bytes().to_vec(), "the header has"),
        ([&4u64.to_le_bytes(), &b"abcd"[..]].concat(), "the header: "),
        (good[..good.len() - 1].to_vec(), "has the offsets"),
        (number(f32::NAN), "has the number NaN"),
        (number(f32::INFINITY), "has the number inf"),
        (number(1e9), "has the number 1000000000"),
        (
            edited(|header| drop(header.remove("conv3b.weight"))),
            "conv3b.weight is missing",
        ),
        (
            set("conv1a.bias", "dtype", json!("F64")),
            r#"conv1a.bias has numbers of the type "F64""#,
        ),
        (
            set("conv1a.bias", "dtype", json!("F16")),
            "conv1a.bias has the offsets",
        ),
        (
            set("conv2a.weight", "shape", json!([2, 3, 3, 3])),
            "conv2a.weight has the shape [2 3 3 3], want [3 2 3 3]",
        ),
        (
            set("conv1a.bias", "shape", json!([17])),
            "conv1a.bias has the shape [17], want one size from 1 to 16",
        ),
        (
            set("conv1a.bias", "shape", json!(vec![0; 1000])),
            "conv1a.bias has 1000 dimensions",
        ),
        (
            set("conv1a.bias", "shape", json!([0])),
            "conv1a.bias has the shape [0]",
        ),
        (
            set("conv1a.bias", "data_offsets", json!([-8, 0])),
            "conv1a.bias has the offsets -8 to 0",
        ),
        (
            set("conv1a.bias", "data_offsets", json!([i64::MIN, i64::MAX])),
            "conv1a.bias has the offsets",
        ),
        (
            set("conv1a.bias", "data_offsets", json!([8, 0])),
            "conv1a.bias has the offsets 8 to 0",
        ),
        (
            set("final_fc1.bias", "shape", json!([72])),
            "final_fc1.bias has the length 72, want 24 or 73",
        ),
        (
            set("lstm1.bias_ih_l0", "shape", json!([23])),
            "want a multiple of 4",
        ),
        (edited(shorter_back), "6 cells one way and 1 the other"),
    ] {
        refuses(GOOD, &weights, want);
    }
}
