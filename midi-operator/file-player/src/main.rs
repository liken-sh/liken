use std::path::Path;
use std::process::ExitCode;

use clock::Ending;

fn main() -> ExitCode {
    let arguments: Vec<String> = std::env::args().skip(1).collect();
    let env = |name: &str| std::env::var(name).unwrap_or_default();
    match Ending::on_signals()
        .and_then(|ending| file_player::run(Path::new("/"), &arguments, &env, &ending))
    {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("file-player: {error}");
            ExitCode::FAILURE
        }
    }
}
