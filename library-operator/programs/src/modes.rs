//! The modes of the binary.

use crate::Program;

/// One mode: the argument that selects it, what it does, and its whole program.
pub struct Mode {
    pub name: &'static str,
    pub does: &'static str,
    /// An error ends the process with a failure, and main writes it to the log.
    pub run: fn(&Program) -> Result<(), String>,
}

/// A mode is a constant in the module that has its program, and one line here.
pub const MODES: &[&Mode] = &[
    &crate::scan::MODE,
    &crate::close::MODE,
    &crate::cleanup::MODE,
    &crate::progress::MODE,
    &crate::jellyfin::MODE,
    &crate::jellyfin::backfill::MODE,
    &crate::report::MODE,
    &crate::titles_place::MODE,
    &crate::facts::MODE,
];

/// What the arguments ask for.
pub enum Chosen {
    Mode(&'static Mode),
    Help,
    Unknown,
}

/// Reads the arguments after the name of the program. A mode takes its settings from the
/// environment, so there is exactly one argument.
pub fn chosen(arguments: impl IntoIterator<Item = String>) -> Chosen {
    let mut arguments = arguments.into_iter();
    let (Some(first), None) = (arguments.next(), arguments.next()) else {
        return Chosen::Unknown;
    };
    if first == "--help" {
        return Chosen::Help;
    }
    match MODES.iter().find(|mode| mode.name == first) {
        Some(mode) => Chosen::Mode(mode),
        None => Chosen::Unknown,
    }
}

/// The text of `--help`.
pub fn usage() -> String {
    let widest = MODES.iter().map(|mode| mode.name.len()).max().unwrap_or(0);
    let lines: String = MODES
        .iter()
        .map(|mode| format!("  {:widest$}  {}\n", mode.name, mode.does))
        .collect();
    format!(
        "usage: library-operator-programs MODE\n\nlibrary-operator writes the mode and its environment.\n\n{lines}"
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    fn chosen_by(arguments: &[&str]) -> Chosen {
        chosen(arguments.iter().map(ToString::to_string))
    }

    #[test]
    fn each_mode_is_chosen_by_its_name_and_is_in_the_usage() {
        for mode in MODES {
            assert!(
                matches!(chosen_by(&[mode.name]), Chosen::Mode(found) if found.name == mode.name)
            );
            assert!(
                usage().contains(&format!("  {}", mode.name)),
                "{}",
                mode.name
            );
        }
    }

    /// The operator's own test proves that its containers run these modes and no others.
    #[test]
    fn the_modes_are_those_that_the_containers_run() {
        #[derive(serde::Deserialize)]
        struct Containers {
            modes: Vec<String>,
        }
        let text = include_str!("../testdata/containers.json");
        let containers: Containers = serde_json::from_str(text).unwrap();
        let mut modes: Vec<_> = MODES.iter().map(|mode| mode.name).collect();
        modes.sort_unstable();
        assert_eq!(modes, containers.modes);
    }

    #[test]
    fn help_is_an_argument_of_its_own() {
        assert!(matches!(chosen_by(&["--help"]), Chosen::Help));
    }

    #[test]
    fn everything_else_is_unknown() {
        for arguments in [&[][..], &["walk"], &["scan", "twice"], &["--help", "scan"]] {
            assert!(
                matches!(chosen_by(arguments), Chosen::Unknown),
                "{arguments:?}"
            );
        }
    }
}
