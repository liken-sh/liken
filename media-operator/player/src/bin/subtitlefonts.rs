//! subtitlefonts writes copies of the fonts whose subtitles would draw too small. The build of
//! the player image runs it. `subtitle_fonts` says what it changes.

use std::path::PathBuf;
use std::process::ExitCode;

use media_player::subtitle_fonts;

fn main() -> ExitCode {
    let arguments: Vec<PathBuf> = std::env::args_os().skip(1).map(PathBuf::from).collect();
    let [house, fonts, copies] = arguments.as_slice() else {
        eprintln!("usage: subtitlefonts <house font> <fonts> <copies>");
        return ExitCode::from(2);
    };
    match subtitle_fonts::fit(house, fonts, copies) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("subtitlefonts: {error}");
            ExitCode::FAILURE
        }
    }
}
