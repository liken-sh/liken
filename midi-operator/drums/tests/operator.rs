//! The operator reads the list of the drums, and finds the default form by a rule of its own.
//! `ourdrums_test.go` compares it with what the drums do, from files that the drums write.

mod image;

use std::fs;

#[test]
fn the_files_for_the_operator_are_of_these_drums() {
    for (name, text) in image::for_the_operator() {
        let path = image::of_the_operator().join(name);
        let written = fs::read_to_string(&path).unwrap_or_default();
        assert!(
            written == text,
            "testdata/{name} is from before a change. Run: cargo run -p drums --example for-the-operator"
        );
    }
}
