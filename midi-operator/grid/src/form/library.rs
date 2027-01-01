use std::collections::HashMap;
use std::fmt::Write;
use std::fs;
use std::path::Path;

use clock::error_text;
use clock::log::{quoted, quoted_list};

use super::{Form, either, show};
use crate::files_below;
use crate::label::{is_word, read_number};

/// A form of the image, with what the name of its file says.
#[derive(Clone, Debug)]
pub struct Named {
    /// How a Control Change selects it, from 1 to 127.
    pub number: usize,
    pub name: String,
    pub form: Form,
}

/// Says what's wrong with the parts of a form, which only the program can read.
pub type Check<'a> = &'a dyn Fn(&Form) -> Result<(), String>;

/// Reads the forms of a program, in the order of their numbers. When it can't use some, the
/// error names each of them. An image without the directory has no forms.
pub fn load(program: &str, directory: &Path, check: Check) -> Result<Vec<Named>, String> {
    if !directory.exists() {
        return Ok(Vec::new());
    }
    let shown = directory.display();
    let files =
        files_below(directory).map_err(|error| format!("reading the forms in {shown}: {error}"))?;
    let (mut forms, mut failed) = (Vec::new(), Vec::new());
    let mut taken: HashMap<String, &str> = HashMap::new();
    for file in &files {
        let read = || {
            let (number, name) = read_name(file)?;
            let form = read_file(&directory.join(file), check)?;
            Ok::<_, String>(Named { number, name, form })
        };
        let form = match read() {
            Ok(form) => form,
            Err(error) => {
                failed.push(format!("{file}: {error}"));
                continue;
            }
        };
        let mut claims = vec![
            format!("has the number {}", form.number),
            format!("has the name {}", quoted(&form.name)),
        ];
        let styles = form.form.default_for.iter();
        claims.extend(styles.map(|style| format!("is the default for {style}")));
        for claim in claims {
            if let Some(other) = taken.get(&claim) {
                failed.push(format!("{file}: {other} already {claim}, choose another"));
            } else {
                taken.insert(claim, file);
            }
        }
        forms.push(form);
    }
    if !failed.is_empty() {
        return Err(format!(
            "the {program} can't use these forms in {shown}:\n{}",
            failed.join("\n")
        ));
    }
    forms.sort_by_key(|form| form.number);
    Ok(forms)
}

fn read_file(path: &Path, check: Check) -> Result<Form, String> {
    let text = fs::read(path).map_err(|error| error_text(&error))?;
    let form = Form::read(&String::from_utf8_lossy(&text))?;
    check(&form)?;
    Ok(form)
}

/// Reads the name of a file such as `002-signpost.txt`.
fn read_name(file: &str) -> Result<(usize, String), String> {
    let parts = file
        .strip_suffix(".txt")
        .and_then(|file| file.split_once('-'));
    let parts = parts.and_then(|(number, name)| Some((read_number(number)?, name)));
    let (number, name) = parts.filter(|(_, name)| is_word(name)).ok_or(
        "the file's name isn't <number>-<name>.txt in lowercase letters, digits, and hyphens, such as 002-signpost.txt",
    )?;
    if !(1..=127).contains(&number) {
        return Err(format!("the number is {number}, want 1 to 127"));
    }
    Ok((number, name.to_owned()))
}

/// Writes the list of the forms for the operator, which comes after the patterns in
/// `/sequencer.yaml`.
pub fn describe(forms: &[Named]) -> String {
    let mut list = String::new();
    if !forms.is_empty() {
        list.push_str("forms:\n");
    }
    for Named { number, name, form } in forms {
        let _ = write!(list, "  - {{ name: {}, number: {number}", quoted(name));
        if let Some((beats, unit)) = form.meter {
            let _ = write!(list, ", beats: {beats}, unit: {unit}");
        }
        if !form.default_for.is_empty() {
            let styles: Vec<String> = form.default_for.iter().map(|style| quoted(style)).collect();
            let _ = write!(list, ", defaultFor: [{}]", styles.join(", "));
        }
        list.push_str(" }\n");
    }
    list
}

/// Returns the picture for the arguments after the word show: the name of a form or the
/// path of a file, and the bars of a loop.
pub fn show_command(
    program: &str,
    directory: &Path,
    check: Check,
    arguments: &[String],
) -> Result<String, String> {
    let (wanted, length) = match arguments {
        [wanted] => (wanted, None),
        [wanted, option, bars] if option == "--loop" => {
            let length = bars.parse().ok().filter(|bars| (1..=32).contains(bars));
            let wrong = || format!("--loop is {}, want 1 to 32 bars", quoted(bars));
            (wanted, Some(length.ok_or_else(wrong)?))
        }
        _ => {
            return Err(format!(
                "the arguments after show are {}, want a form or a file, and the bars of a loop if there is one, such as: show signpost --loop 12",
                quoted_list(arguments)
            ));
        }
    };
    // A person who writes a form wants to see it before it's in an image.
    if wanted.ends_with(".txt") {
        let form = read_file(Path::new(wanted), check);
        let form = form.map_err(|error| format!("reading the form {wanted}: {error}"))?;
        return Ok(show(wanted, &form, length));
    }
    let forms = load(program, directory, check)?;
    let form = forms.iter().find(|form| form.name == *wanted);
    let form = form.ok_or_else(|| {
        let names: Vec<&str> = forms.iter().map(|form| &form.name[..]).collect();
        let want = if names.is_empty() {
            format!("{} has none", directory.display())
        } else {
            format!("want {}", either(&names))
        };
        format!("there's no form named {}, {want}", quoted(wanted))
    })?;
    Ok(show(&form.name, &form.form, length))
}
