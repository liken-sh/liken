//! Which night a question about a moment gets.

use jiff::{Timestamp, ToSpan};
use serde_json::{Value, json};
use sky::orientation::Orientation;
use sky::sky::Sky;

fn night(time: &str, latitude: f64, longitude: f64) -> Value {
    let site = json!({"latitudeDegrees": latitude, "longitudeDegrees": longitude});
    let question = json!({"time": time, "site": site}).to_string();
    let sky = Sky::new(Orientation::bundled().unwrap());
    sky.ask("night", question.as_bytes()).unwrap()
}

fn time(value: &Value) -> Timestamp {
    value.as_str().unwrap().parse().unwrap()
}

fn altitude_of_the_sun(time: &Value, latitude: f64, longitude: f64) -> f64 {
    let answer = night(time.as_str().unwrap(), latitude, longitude);
    answer["sun"]["altitudeDegrees"].as_f64().unwrap()
}

#[test]
fn a_moment_gets_the_night_it_is_in_or_the_next_one() {
    let first = night("2026-12-22T04:00:00Z", 43.9317, 5.7133);
    let at = |field: &str, seconds: i64| (time(&first[field]) + seconds.seconds()).to_string();
    let second = night("2026-12-23T04:00:00Z", 43.9317, 5.7133);
    let cases = [
        ("in the morning", "2026-12-21T10:00:00Z".to_string(), &first),
        ("just before noon", at("noonBefore", -1), &first),
        ("at noon", at("noonBefore", 0), &first),
        ("a second before sunset", at("start", -1), &first),
        ("in the evening's twilight", at("start", 900), &first),
        ("before midnight", at("midnight", -1), &first),
        ("after midnight", at("midnight", 1), &first),
        ("in the morning's twilight", at("end", -900), &first),
        ("a second before sunrise", at("end", -1), &first),
        ("at sunrise", at("end", 0), &second),
        (
            "the next morning",
            "2026-12-22T10:00:00Z".to_string(),
            &second,
        ),
    ];
    for (when, asked, want) in cases {
        let answer = night(&asked, 43.9317, 5.7133);
        for field in ["noonBefore", "start", "midnight", "end", "noonAfter"] {
            assert_eq!(answer[field], want[field], "{field}, asked {when}");
        }
    }
}

#[test]
fn sunset_and_sunrise_have_the_altitude_of_an_almanac() {
    let answer = night("2026-12-22T04:00:00Z", 43.9317, 5.7133);
    for field in ["start", "end"] {
        let altitude = altitude_of_the_sun(&answer[field], 43.9317, 5.7133);
        assert!(
            (altitude + 0.833).abs() < 0.003,
            "{field} at {altitude} degrees"
        );
    }
}

// A client that asks again at each noon after gets every night once. The
// sites have a sun that rises each day, a midnight sun and a polar night,
// and the longitudes at which the clock's day changes.
#[test]
fn the_nights_follow_each_other() {
    let sites = [
        (0.0, 0.0),
        (43.9317, 5.7133),
        (69.3493, 20.3647),
        (-75.1, 123.35),
        (-17.0, 180.0),
        (-17.0, -180.0),
        (89.9, 100.0),
        (-90.0, 0.0),
    ];
    for (latitude, longitude) in sites {
        for month in ["03", "06", "09", "12"] {
            let mut last = night(&format!("2027-{month}-19T05:00:00Z"), latitude, longitude);
            for _ in 0..3 {
                let next = night(last["noonAfter"].as_str().unwrap(), latitude, longitude);
                let at = format!("{latitude} {longitude}: {next:#}");
                assert_eq!(next["noonBefore"], last["noonAfter"], "{at}");
                let moments = ["noonBefore", "start", "midnight", "end", "noonAfter"]
                    .map(|field| time(&next[field]));
                assert!(moments.is_sorted(), "{at}");
                last = next;
            }
        }
    }
}

// The next night's turn comes at the noon after, because there is no
// sunrise.
#[test]
fn a_sun_that_stays_up_has_an_empty_night() {
    let answer = night("2026-06-21T12:00:00Z", 69.3493, 20.3647);
    let sun = &answer["sun"];
    assert_eq!(answer["start"], answer["midnight"]);
    assert_eq!(answer["end"], answer["midnight"]);
    assert!(sun["lowest"]["altitudeDegrees"].as_f64().unwrap() > 0.0);
    let never = json!({"belowAtMidnight": false, "sets": null, "rises": null});
    for limit in ["horizon", "civil", "nautical", "astronomical"] {
        assert_eq!(sun[limit], never, "{limit}");
    }
    let noon = time(&answer["noonAfter"]);
    let morning = night(&(noon - 1.second()).to_string(), 69.3493, 20.3647);
    assert_eq!(morning["midnight"], answer["midnight"]);
    let next = night(&noon.to_string(), 69.3493, 20.3647);
    assert_eq!(next["noonBefore"], answer["noonAfter"]);
}

#[test]
fn a_sun_that_stays_down_has_a_night_from_noon_to_noon() {
    let answer = night("2026-12-21T12:00:00Z", 69.3493, 20.3647);
    let sun = &answer["sun"];
    assert_eq!(
        sun["horizon"],
        json!({"belowAtMidnight": true, "sets": null, "rises": null})
    );
    assert_eq!(answer["start"], answer["noonBefore"]);
    assert_eq!(answer["end"], answer["noonAfter"]);
    // The sun is above -6 degrees at noon, so there is a twilight each day.
    assert!(sun["civil"]["sets"].is_string() && sun["civil"]["rises"].is_string());
}

// Around midsummer at 51.5 degrees, the sun gets below -12 degrees and
// not below -18.
#[test]
fn a_summer_night_that_never_gets_dark_says_so() {
    let sun = &night("2026-06-21T20:00:00Z", 51.4778, -0.0015)["sun"];
    assert_eq!(sun["nautical"]["belowAtMidnight"], true);
    assert_eq!(
        sun["astronomical"],
        json!({"belowAtMidnight": false, "sets": null, "rises": null})
    );
}

#[test]
fn an_answer_after_the_table_of_the_orientation_says_so() {
    for (asked, expired) in [
        ("2027-06-01T00:00:00Z", false),
        ("2031-06-01T00:00:00Z", true),
    ] {
        let answer = night(asked, 43.9317, 5.7133);
        assert_eq!(answer["earthOrientationExpired"], expired, "{asked}");
    }
}
