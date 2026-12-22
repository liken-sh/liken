//! Checks the default answers of the Go fake in client/clienttest/. Each
//! file in answers/ has a question and its answer, and the server has to
//! give exactly that answer. `make answers` writes the files again after a
//! change to the calculations.
//!
//! The frame and the catalog are synthetic, and this file draws both.

mod field;

use field::frame::Frame;
use field::{CAMERA, Camera};
use plate_solver::catalog;
use plate_solver::server::Ready;
use plate_solver::worker::Sources;
use serde_json::{Value, json};
use tempfile::TempDir;

/// Asserts that a file has this question and answer, or writes it.
fn check(name: &str, question: &Value, answer: &Value) {
    let root = env!("CARGO_MANIFEST_DIR");
    let path = format!("{root}/client/clienttest/answers/{name}.json");
    let file = json!({"question": question, "answer": answer});
    if std::env::var_os("PLATE_SOLVER_WRITE_ANSWERS").is_some() {
        std::fs::write(&path, format!("{file:#}\n")).unwrap();
        return;
    }
    let saved: Value = serde_json::from_str(&std::fs::read_to_string(&path).unwrap()).unwrap();
    let hint = "Run `make answers` if the change is right";
    assert_eq!(saved, file, "{path} differs. {hint}");
}

#[test]
fn the_fake_gives_the_answers_of_the_server() {
    let directory = TempDir::new().unwrap();
    let at = |name: &str| directory.path().join(name);
    let camera = Camera {
        width: 800,
        height: 600,
        scale: 2.0,
        ..CAMERA
    };
    let sky = field::sky(1);
    field::write_catalog(&at("catalog.bin"), &sky);
    let stars = camera.stars(&sky);
    Frame::new(camera.width, camera.height)
        .with_stars(&stars, 3.5)
        .write(&at("m31.fits"), 16);
    let sources = Sources {
        frames: Some(directory.path().into()),
        catalog: Some(at("catalog.bin")),
    };

    let question = json!({"frame": "m31.fits"});
    let found = sources
        .answer("stars", question.to_string().as_bytes())
        .unwrap();
    check("stars", &question, &found);

    let found = serde_json::from_value(found["stars"].clone()).unwrap();
    let question = serde_json::to_value(camera.question(found)).unwrap();
    let solved = sources
        .answer("solve", question.to_string().as_bytes())
        .unwrap();
    assert_eq!(solved["solved"], true);
    check("solve", &question, &solved);

    let catalog = Some(catalog::describe(
        &catalog::open(&at("catalog.bin")).unwrap(),
    ));
    let ready = Ready {
        frames: true,
        catalog: &catalog,
    };
    check("ready", &Value::Null, &serde_json::to_value(ready).unwrap());
}
