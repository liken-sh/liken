//! Makes the MIDI files of the drums from the text in `patterns/`. The build of the
//! image runs it as `drum-patterns <from> <to>`.

use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use clock::error_text;

fn main() -> ExitCode {
    let arguments: Vec<PathBuf> = std::env::args_os().skip(1).map(PathBuf::from).collect();
    let [from, to] = &arguments[..] else {
        eprintln!("usage: drum-patterns <from> <to>");
        return ExitCode::from(2);
    };
    match convert(from, to) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("{error}");
            ExitCode::FAILURE
        }
    }
}

/// Writes `<to>/<style>/<name>.mid` for each `<from>/<style>/<name>.txt`. It tries
/// every pattern, so its error names all that are wrong.
fn convert(from: &Path, to: &Path) -> Result<(), String> {
    let files = grid::files_below(from).unwrap_or_default();
    let texts: Vec<&String> = files
        .iter()
        .filter(|file| file.ends_with(".txt") && file.matches('/').count() == 1)
        .collect();
    if texts.is_empty() {
        return Err(format!(
            "{} has no patterns, want files such as rock/001-straight-eighths.txt",
            from.display()
        ));
    }
    let failed: Vec<String> = texts
        .into_iter()
        .filter_map(|file| {
            let error =
                convert_file(&from.join(file), &to.join(file).with_extension("mid")).err()?;
            Some(format!("{}: {error}", from.join(file).display()))
        })
        .collect();
    if failed.is_empty() {
        Ok(())
    } else {
        Err(failed.join("\n"))
    }
}

fn convert_file(from: &Path, to: &Path) -> Result<(), String> {
    let text = fs::read(from).map_err(|error| error_text(&error))?;
    let file = drums::notation::parse(&String::from_utf8_lossy(&text))?;
    let written =
        fs::create_dir_all(to.parent().unwrap_or(to)).and_then(|()| fs::write(to, file.bytes()));
    written.map_err(|error| format!("writing {}: {}", to.display(), error_text(&error)))
}
