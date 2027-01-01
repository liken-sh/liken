//! Writes the files that the tests of the operator have from the drums and the bass: their lists,
//! and the form that each one plays for each pattern and each number. Run it in `midi-operator/`
//! after a change of a pattern or a form:
//!
//!     cargo run -p bass --example for-the-operator

#[path = "../tests/operator.rs"]
mod operator;

use std::fs;

fn main() -> std::io::Result<()> {
    for (name, text) in operator::files() {
        fs::write(operator::directory().join(name), text)?;
    }
    Ok(())
}
