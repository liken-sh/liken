//! Reads the texts of testdata/notation.txt, which also has the answers of the Go package
//! that this module replaced.

use clock::log::quoted;
use clock::room::Recording;
use drums::notation::parse;

#[test]
fn each_text_has_the_same_answer() {
    let all = Recording::read_all(include_str!("../testdata/notation.txt"));
    assert!(all.len() > 30);
    for case in all {
        let answer = match parse(&case.files()[0].1) {
            Ok(file) => {
                let bytes: String = file
                    .bytes()
                    .iter()
                    .map(|byte| format!("{byte:02x}"))
                    .collect();
                format!("> {bytes}\n")
            }
            Err(error) => format!("= {}\n", quoted(&error)),
        };
        assert_eq!(answer, case.story, "case {}", case.name);
    }
}
