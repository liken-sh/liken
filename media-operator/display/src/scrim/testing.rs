//! A film's thumbnails on disk, for tests: trickplay sheets whose cells are
//! all one grey.

use std::path::PathBuf;

use image::{GrayImage, Luma};

pub struct Trickplay(PathBuf);

/// A trickplay directory named for the test that asks for it, removed when
/// the test ends.
pub fn trickplay(name: &str) -> Trickplay {
    let dir = std::env::temp_dir().join(format!(
        "media-display-scrim-{}-{name}.trickplay",
        std::process::id()
    ));
    std::fs::create_dir_all(dir.join("32 - 2x2")).expect("a layout directory");
    Trickplay(dir)
}

impl Trickplay {
    pub fn path(&self) -> &str {
        self.0.to_str().expect("a UTF-8 path")
    }

    /// Writes the sheets for 1200 to 1440 seconds, with every cell at `grey`.
    pub fn fill(&self, grey: u8) {
        for sheet in 30..36 {
            GrayImage::from_pixel(64, 36, Luma([grey]))
                .save(self.0.join(format!("32 - 2x2/{sheet}.jpg")))
                .expect("a sheet to read back");
        }
    }

    /// Leaves something that is not a picture in place of a sheet.
    pub fn spoil(&self, sheet: u32) {
        std::fs::write(self.0.join(format!("32 - 2x2/{sheet}.jpg")), "torn")
            .expect("a sheet that does not decode");
    }
}

impl Drop for Trickplay {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}
