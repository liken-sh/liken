//! Compares the answers with the values that testdata/reference.py computed
//! with ERFA, astropy, and JPL's DE440s ephemeris. A new release of the
//! celestial crates has to pass these.
//!
//! Each test prints the largest error that it saw. Run
//! `cargo test --test reference -- --nocapture` to see them.

use std::collections::HashMap;

use serde_json::{Value, json};
use sky::instant;
use sky::orientation::Orientation;
use sky::sky::Sky;

/// One row of a file, by the names in its header.
struct Row(HashMap<String, String>);

impl Row {
    fn text(&self, name: &str) -> &str {
        &self.0[name]
    }

    fn number(&self, name: &str) -> f64 {
        self.text(name).parse().expect("a number")
    }

    /// Asks a question with this row's site, time, and orientation of the
    /// Earth.
    fn ask(&self, question: &str, fields: Value) -> Value {
        let sky = Sky::new(Orientation::Fixed {
            ut1_minus_utc_seconds: self.number("ut1_utc"),
            pole_x_arcseconds: self.number("pole_x"),
            pole_y_arcseconds: self.number("pole_y"),
        });
        let mut asked = json!({
            "time": self.text("time"),
            "site": {
                "latitudeDegrees": self.number("latitude"),
                "longitudeDegrees": self.number("longitude"),
                "heightMeters": self.number("height"),
            },
        });
        let fields = fields.as_object().unwrap().clone();
        asked.as_object_mut().unwrap().extend(fields);
        sky.ask(question, asked.to_string().as_bytes()).unwrap()
    }
}

fn rows(file: &str) -> Vec<Row> {
    let path = format!("{}/testdata/{file}", env!("CARGO_MANIFEST_DIR"));
    let text = std::fs::read_to_string(path).unwrap();
    let mut lines = text.lines().map(|line| line.split(',').map(String::from));
    let header: Vec<String> = lines.next().unwrap().collect();
    lines
        .map(|cells| Row(header.iter().cloned().zip(cells).collect()))
        .collect()
}

/// The largest value of a test, and the row that it came from.
#[derive(Default)]
struct Worst(f64, String);

impl Worst {
    fn see(&mut self, error: f64, row: &Row, what: &str) {
        if error >= self.0 || error.is_nan() {
            let place = [
                row.text("time"),
                row.text("latitude"),
                row.text("longitude"),
            ];
            *self = Self(error, format!("{what} at {}", place.join(" ")));
        }
    }

    fn within(self, limit: f64, unit: &str) {
        println!("the largest error is {:.6} {unit}: {}", self.0, self.1);
        assert!(
            self.0 <= limit,
            "{} {unit} is over {limit}: {}",
            self.0,
            self.1
        );
    }
}

/// The angle on the sky between two directions, in arcseconds.
fn apart((ra, dec): (f64, f64), (other_ra, other_dec): (f64, f64)) -> f64 {
    let half = |a: f64, b: f64| ((a - b).to_radians() / 2.0).sin().powi(2);
    let cosines = dec.to_radians().cos() * other_dec.to_radians().cos();
    let square = half(dec, other_dec) + cosines * half(ra, other_ra);
    2.0 * square.sqrt().asin().to_degrees() * 3600.0
}

/// The errors of a place, of the date and in the local sky.
fn errors(answer: &Value, row: &Row) -> [f64; 2] {
    let got = |name: &str| answer[name].as_f64().unwrap();
    [
        apart(
            (got("raOfDateDegrees"), got("decOfDateDegrees")),
            (row.number("ra_of_date"), row.number("dec_of_date")),
        ),
        apart(
            (got("azimuthDegrees"), got("altitudeDegrees")),
            (row.number("azimuth"), row.number("altitude")),
        ),
    ]
}

// The crates and ERFA implement the same IAU models. What is left is the
// rounding of the answer, to 0.36 milliarcseconds.
#[test]
fn a_position_agrees_with_erfa() {
    let mut worst = Worst::default();
    for row in rows("positions.csv") {
        let star = json!({"raDegrees": row.number("ra"), "decDegrees": row.number("dec")});
        let answer = row.ask("position", star);
        for error in errors(&answer, &row) {
            worst.see(error, &row, "a star");
        }
    }
    worst.within(0.001, "arcseconds");
}

// The ephemerides of the crates are fits to other observations than JPL's
// DE440s, and the farther a planet is, the more they differ.
//
// The crate bends the light of a planet that is behind the sun by as much as
// it bends a star's, and the light of a planet bends less, because it starts
// closer to the sun. So within ten degrees of the sun each planet has a
// limit of 0.3 arcseconds or its own, the larger one.
#[test]
fn a_body_agrees_with_jpl() {
    // Each body's limits on the sky, in arcseconds, and of its distance, in
    // millionths.
    let limits = [
        ("sun", 0.02, 2.0),
        ("moon", 0.05, 2.0),
        ("mercury", 0.05, 2.0),
        ("venus", 0.05, 2.0),
        ("mars", 0.05, 2.0),
        ("jupiter", 0.05, 2.0),
        ("saturn", 0.05, 2.0),
        ("uranus", 0.8, 2.0),
        ("neptune", 0.2, 2.0),
        ("pluto", 2.0, 15.0),
    ];
    let rows = rows("bodies.csv");
    let place = |row: &Row| (row.number("ra_of_date"), row.number("dec_of_date"));
    let of = |body| rows.iter().filter(move |row| row.text("body") == body);
    for (body, limit, distance_limit) in limits {
        let mut worst = Worst::default();
        let mut near_the_sun = Worst::default();
        let mut farthest = Worst::default();
        // Every body has the same times and sites, in the same order.
        for (row, sun) in of(body).zip(of("sun")) {
            let answer = row.ask("body", json!({"body": body}));
            let near = apart(place(row), place(sun)) < 10.0 * 3600.0;
            let planet = body != "sun" && body != "moon";
            let worst = if near && planet {
                &mut near_the_sun
            } else {
                &mut worst
            };
            for error in errors(&answer, row) {
                worst.see(error, row, body);
            }
            let distance = row.number("distance");
            let error = (answer["distanceAu"].as_f64().unwrap() / distance - 1.0).abs();
            farthest.see(error * 1e6, row, body);
        }
        worst.within(limit, "arcseconds");
        near_the_sun.within(f64::max(limit, 0.3), "arcseconds near the sun");
        farthest.within(distance_limit, "millionths of the distance");
    }
}

// The phase is a part of `night`. The Earth's center sees 0.01 percent
// differently from where the light time would put it.
#[test]
fn the_moons_phase_agrees_with_astropy() {
    let mut worst = Worst::default();
    for row in rows("bodies.csv")
        .iter()
        .filter(|row| row.text("body") == "moon")
    {
        let moon = &row.ask("night", json!({}))["moon"];
        let lit = moon["illuminatedFraction"].as_f64().unwrap();
        worst.see((lit - row.number("illuminated")).abs(), row, "the moon");
        let waxing = row.text("waxing") == "1";
        assert_eq!(moon["waxing"], waxing, "waxing at {}", row.text("time"));
    }
    worst.within(0.0002, "of the disk");
}

/// The time between two times of an answer, in seconds. Both have to be
/// there, or neither.
fn seconds_apart(got: &Value, want: &str, what: &str, row: &Row) -> f64 {
    let place = [
        row.text("time"),
        row.text("latitude"),
        row.text("longitude"),
    ]
    .join(" ");
    let got = got.as_str().unwrap_or_default();
    assert_eq!(
        got.is_empty(),
        want.is_empty(),
        "{what} is {got:?}, want {want:?}, at {place}"
    );
    if want.is_empty() {
        return 0.0;
    }
    let seconds = |text| instant::parse(text).unwrap().seconds as f64;
    (seconds(got) - seconds(want)).abs()
}

// Each side finds the first whole second after a crossing, so a crossing
// close to a whole second can differ by one. A star near a pole crosses the
// horizon at a tenth of an arcsecond a second, and the rounding of its
// place adds another second.
#[test]
fn a_rise_agrees_with_erfa() {
    let trees = [
        (0, 12),
        (60, 25),
        (110, 8),
        (110, 40),
        (150, 40),
        (150, 5),
        (200, 15),
        (290, 30),
        (330, 10),
    ]
    .map(|(azimuth, altitude)| json!({"azimuthDegrees": azimuth, "altitudeDegrees": altitude}));
    let mut worst = Worst::default();
    for row in rows("rises.csv") {
        let trees = trees.iter().filter(|_| row.text("horizon") == "trees");
        let answer = row.ask(
            "rise",
            json!({
                "spanHours": 24,
                "horizon": trees.collect::<Vec<_>>(),
                "positions": [{"raDegrees": row.number("ra"), "decDegrees": row.number("dec")}],
            }),
        );
        let target = &answer["targets"][0];
        assert_eq!(target["above"], row.text("above") == "1");
        for name in ["rises", "sets"] {
            let error = seconds_apart(&target[name], row.text(name), name, &row);
            worst.see(error, &row, name);
        }
    }
    worst.within(2.0, "seconds");
}

// The crossings have the limit of a rise. At 89.5 degrees the sun climbs so
// slowly that an error of 0.02 arcseconds in its place is a second.
//
// The altitude hardly changes around the lowest moment, so that moment has
// a wider limit. After the end of the forecast of the Earth's pole, astropy
// uses a mean pole and sky uses 0, and the altitudes differ by the 0.3
// arcseconds between the two.
#[test]
fn a_night_agrees_with_astropy() {
    let (mut crossings, mut lowest, mut moon) = <(Worst, Worst, Worst)>::default();
    let mut depth = Worst::default();
    for row in rows("nights.csv") {
        let answer = row.ask("night", json!({}));
        let (sun, moons) = (&answer["sun"], &answer["moon"]);
        for (name, column) in [
            ("noonBefore", "noon_before"),
            ("midnight", "midnight"),
            ("noonAfter", "noon_after"),
            ("start", "start"),
            ("end", "end"),
        ] {
            let error = seconds_apart(&answer[name], row.text(column), column, &row);
            crossings.see(error, &row, column);
        }
        for limit in ["horizon", "civil", "nautical", "astronomical"] {
            for name in ["sets", "rises"] {
                let column = format!("{limit}_{name}");
                let error = seconds_apart(&sun[limit][name], row.text(&column), &column, &row);
                crossings.see(error, &row, &column);
            }
        }
        let error = seconds_apart(&sun["lowest"]["time"], row.text("lowest"), "lowest", &row);
        lowest.see(error, &row, "lowest");
        let altitude = sun["lowest"]["altitudeDegrees"].as_f64().unwrap();
        let error = (altitude - row.number("lowest_altitude")).abs() * 3600.0;
        depth.see(error, &row, "lowest");
        assert_eq!(moons["aboveAtStart"], row.text("moon_above") == "1");
        for name in ["rises", "sets"] {
            let column = format!("moon_{name}");
            let error = seconds_apart(&moons[name], row.text(&column), &column, &row);
            moon.see(error, &row, &column);
        }
    }
    crossings.within(2.0, "seconds");
    lowest.within(5.0, "seconds");
    depth.within(0.5, "arcseconds");
    moon.within(2.0, "seconds");
}

/// The rule of observatory-operator/dawn.go, as the README gives it: a
/// night ends at the first rise of the sun through a limit, from the darkest
/// one, or else at the noon after. A moment after that is in the next night.
fn dawn(row: &Row) -> Value {
    let end = |night: &Value| {
        let limits = ["astronomical", "nautical", "civil", "horizon"];
        let mut rises = limits.iter().map(|limit| &night["sun"][limit]["rises"]);
        rises
            .find(|rises| !rises.is_null())
            .unwrap_or(&night["noonAfter"])
            .clone()
    };
    let night = row.ask("night", json!({}));
    let tonight = end(&night);
    // RFC 3339 times in UTC sort as text.
    if tonight.as_str() > Some(row.text("time")) {
        return tonight;
    }
    end(&row.ask("night", json!({"time": night["noonAfter"]})))
}

#[test]
fn a_caller_finds_the_dawn_of_observatory_operator() {
    let rows = &rows("dawns.csv");
    // Each site has a thread, because a year at four sites takes a while.
    let worst = std::thread::scope(|scope| {
        let year = move |site| {
            let mut worst = Worst::default();
            for row in rows.iter().filter(|row| row.text("latitude") == site) {
                let error = seconds_apart(&dawn(row), row.text("dawn"), "dawn", row);
                worst.see(error, row, "dawn");
            }
            worst
        };
        ["70.0", "80.0", "89.99", "-75.0"]
            .map(|site| scope.spawn(move || year(site)))
            .map(|year| year.join().unwrap())
    });
    for worst in worst {
        worst.within(2.0, "seconds");
    }
}
