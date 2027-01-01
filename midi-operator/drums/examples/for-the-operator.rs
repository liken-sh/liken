//! Writes the files that the tests of the operator have from the drums: their list, and the
//! form that they play for each pattern and each number. Run it in `midi-operator/` after a
//! change of a pattern or a form:
//!
//!     cargo run -p drums --example for-the-operator

#[path = "../tests/image/mod.rs"]
mod image;

fn main() -> std::io::Result<()> {
    let directory = image::of_the_operator();
    for (name, text) in image::for_the_operator() {
        std::fs::write(directory.join(name), text)?;
    }
    Ok(())
}
