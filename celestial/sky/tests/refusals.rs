//! Each question that is wrong gets one line that names the field and its
//! value.

use serde_json::{Value, json};
use sky::orientation::Orientation;
use sky::sky::{Failure, Sky};

/// Asks a right question with one part of it changed, and returns the
/// refusal.
fn refusal(question: &str, pointer: &str, value: Value) -> String {
    let mut asked = json!({
        "time": "2026-12-22T03:00:00Z",
        "site": {"latitudeDegrees": 43.9317, "longitudeDegrees": 5.7133, "heightMeters": 650},
    });
    let more = match question {
        "position" => json!({"raDegrees": 83.8, "decDegrees": -5.4}),
        "body" => json!({"body": "moon"}),
        "rise" => json!({
            "spanHours": 24,
            "horizon": [{"azimuthDegrees": 0, "altitudeDegrees": 10}],
            "positions": [{"raDegrees": 83.8, "decDegrees": -5.4}],
        }),
        _ => json!({}),
    };
    asked
        .as_object_mut()
        .unwrap()
        .extend(more.as_object().unwrap().clone());
    let (parent, field) = pointer.rsplit_once('/').unwrap();
    match asked.pointer_mut(parent).unwrap() {
        Value::Object(fields) => drop(fields.insert(field.into(), value)),
        other => other[field.parse::<usize>().unwrap()] = value,
    }
    ask(question, &asked.to_string())
}

fn ask(question: &str, text: &str) -> String {
    let sky = Sky::new(Orientation::bundled().unwrap());
    match sky.ask(question, text.as_bytes()) {
        Err(Failure::Refused(why)) => why,
        other => panic!("{question} {text} was not refused: {other:?}"),
    }
}

#[test]
fn a_refusal_names_the_field_and_its_value() {
    let time = "is not an RFC 3339 time from 1973-01-03T00:00:00Z up to 2100-01-01T00:00:00Z";
    let bodies =
        "is not one of sun, moon, mercury, venus, mars, jupiter, saturn, uranus, neptune, pluto";
    let unknown = "is in a field that this question doesn't have";
    let cases = [
        (
            "night",
            "/time",
            json!("tonight"),
            format!("time: \"tonight\" {time}"),
        ),
        (
            "night",
            "/time",
            json!("2150-01-01T00:00:00Z"),
            format!("time: \"2150-01-01T00:00:00Z\" {time}"),
        ),
        (
            "night",
            "/time",
            json!(5),
            "time: 5 is not an RFC 3339 time".into(),
        ),
        (
            "night",
            "/site",
            json!(null),
            "site: null is not an object".into(),
        ),
        (
            "night",
            "/site/latitudeDegrees",
            json!(90.001),
            "site.latitudeDegrees: 90.001 is not from -90 to 90".into(),
        ),
        (
            "night",
            "/site/latitudeDegrees",
            json!("north"),
            "site.latitudeDegrees: \"north\" is not a number".into(),
        ),
        (
            "night",
            "/site/longitudeDegrees",
            json!(200),
            "site.longitudeDegrees: 200 is not from -180 to 180".into(),
        ),
        (
            "night",
            "/site/heightMeters",
            json!(20000),
            "site.heightMeters: 20000 is not from -1000 to 10000".into(),
        ),
        (
            "night",
            "/site/altitude",
            json!(1),
            format!("site.altitude: 1 {unknown}"),
        ),
        (
            "night",
            "/spanHours",
            json!(1),
            format!("spanHours: 1 {unknown}"),
        ),
        (
            "position",
            "/raDegrees",
            json!(-1),
            "raDegrees: -1 is not from 0 to 360".into(),
        ),
        (
            "position",
            "/decDegrees",
            json!(95),
            "decDegrees: 95 is not from -90 to 90".into(),
        ),
        (
            "body",
            "/body",
            json!("earth"),
            format!("body: \"earth\" {bodies}"),
        ),
        (
            "body",
            "/body",
            json!("Moon"),
            format!("body: \"Moon\" {bodies}"),
        ),
        (
            "rise",
            "/spanHours",
            json!(0),
            "spanHours: 0 is not a span of a second up to 48 hours".into(),
        ),
        (
            "rise",
            "/spanHours",
            json!(48.5),
            "spanHours: 48.5 is not a span of a second up to 48 hours".into(),
        ),
        (
            "rise",
            "/positions",
            json!([]),
            "positions: an empty list has nothing to rise or set".into(),
        ),
        (
            "rise",
            "/positions",
            json!({}),
            "positions: an object is not a list".into(),
        ),
        (
            "rise",
            "/positions",
            json!(vec![0; 1001]),
            "positions: a list of 1001 is longer than 1000".into(),
        ),
        (
            "rise",
            "/positions/0",
            json!([]),
            "positions[0]: a list is not an object".into(),
        ),
        (
            "rise",
            "/positions/0/decDegrees",
            json!(-91),
            "positions[0].decDegrees: -91 is not from -90 to 90".into(),
        ),
        (
            "rise",
            "/horizon",
            json!(vec![0; 4097]),
            "horizon: a list of 4097 is longer than 4096".into(),
        ),
        (
            "rise",
            "/horizon/0/azimuthDegrees",
            json!(361),
            "horizon[0].azimuthDegrees: 361 is not from 0 to 360".into(),
        ),
        (
            "rise",
            "/horizon/0/altitudeDegrees",
            json!(null),
            "horizon[0].altitudeDegrees: null is not a number".into(),
        ),
    ];
    for (question, pointer, value, want) in cases {
        assert_eq!(
            refusal(question, pointer, value),
            want,
            "{question} {pointer}"
        );
    }
}

// JSON has no NaN, so the reader stops at it and shows the text around it.
#[test]
fn a_number_that_json_does_not_have_is_refused() {
    for number in ["NaN", "Infinity", "1e999"] {
        let why = ask(
            "night",
            &format!("{{\"site\": {{\"latitudeDegrees\": {number}}}}}"),
        );
        assert!(why.starts_with("the question is not JSON"), "{why}");
        assert!(
            why.contains("latitudeDegrees") && why.contains(number),
            "{why}"
        );
        assert!(!why.contains('\n'), "{why}");
    }
}

#[test]
fn an_unknown_question_gets_the_list() {
    let sky = Sky::new(Orientation::bundled().unwrap());
    let error = sky.ask("tide", b"{}").unwrap_err().to_string();
    assert_eq!(
        error,
        "there is no such question, only /position, /rise, /night, /body"
    );
}

// The caller puts a refusal in a condition, which has a limit of its own.
#[test]
fn a_refusal_cuts_a_long_value_and_a_long_name() {
    let long = "é".repeat(5000);
    let cut = "é".repeat(100);
    let why = refusal("body", "/body", json!(long));
    let value = "é".repeat(99);
    assert!(
        why.starts_with(&format!("body: \"{value}… is not one of sun")),
        "{why}"
    );
    let why = refusal("night", &format!("/{long}"), json!(1));
    assert!(
        why.starts_with(&format!("{cut}…: 1 is in a field")),
        "{why}"
    );
}
