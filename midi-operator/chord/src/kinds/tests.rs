use super::KINDS;

/// The rules of the `CustomResourceDefinition` for the chords of a loop, one for the
/// loop that somebody plays, and one for the loop that somebody teaches.
const CRD: &str = include_str!("../../../../recording-operator/deploy/recorders-crd.yaml");

/// The kinds that the API server takes, from the pattern of each rule.
fn kinds_of_the_crd() -> Vec<Vec<String>> {
    CRD.split("name.matches(r'")
        .skip(1)
        .map(|rule| {
            let (pattern, _) = rule.split_once("')").unwrap();
            let kinds = pattern
                .strip_prefix("^[A-G][#b]?(")
                .and_then(|rest| rest.strip_suffix(")?(/[A-G][#b]?)?$"))
                .expect("a root, a kind or none, and a bass or none");
            kinds
                .split('|')
                .map(|kind| kind.replace(r"\+", "+"))
                .collect()
        })
        .collect()
}

#[test]
fn the_api_server_takes_the_names_that_the_crate_reads() {
    // The pattern has no kind for a major chord, because the kind can be missing.
    let kinds: Vec<_> = KINDS[1..].iter().map(|kind| kind.0).collect();
    assert_eq!(kinds_of_the_crd(), [kinds.clone(), kinds]);
}
