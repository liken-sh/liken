//! Makes the tunes of the image. Its build runs it as `tunes <directory>`.

use std::path::Path;
use std::process::ExitCode;

fn main() -> ExitCode {
    let arguments: Vec<String> = std::env::args().skip(1).collect();
    let [directory] = &arguments[..] else {
        eprintln!("usage: tunes <directory>");
        return ExitCode::from(2);
    };
    match file_player::tunes::write(Path::new(directory)) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("tunes: {error}");
            ExitCode::FAILURE
        }
    }
}
