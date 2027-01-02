use super::*;

const TMDB: &str = "tmdb";
const WIKIDATA: &str = "wikidata";

fn keyword(name: &str, source: &str) -> Keyword {
    Keyword {
        name: name.to_owned(),
        provider: Names::one(source),
        ..Keyword::default()
    }
}

fn of_both(name: &str) -> Keyword {
    Keyword {
        provider: Names::from(texts(&[TMDB, WIKIDATA])),
        ..keyword(name, TMDB)
    }
}

fn existing(name: &str) -> Keyword {
    Keyword {
        existing: true,
        ..keyword(name, TMDB)
    }
}

fn removed(name: &str) -> Keyword {
    Keyword {
        removed: true,
        ..keyword(name, TMDB)
    }
}

fn texts(names: &[&str]) -> Vec<String> {
    names.iter().map(ToString::to_string).collect()
}

fn gave(source: &'static str, names: &[&str]) -> Answer {
    Answer {
        source,
        said: Said::Names(texts(names)),
    }
}

fn failed(source: &'static str) -> Answer {
    Answer {
        source,
        said: Said::Failed,
    }
}

struct Case {
    what: &'static str,
    held: Vec<Keyword>,
    tags: &'static [&'static str],
    answers: Vec<Answer>,
    entries: Vec<Keyword>,
    add: &'static [&'static str],
    drop: &'static [&'static str],
}

#[test]
fn an_answer_is_merged_with_what_the_file_holds() {
    let (heist, harbor) = (keyword("heist", TMDB), keyword("harbor", TMDB));
    let class = keyword("heist film", WIKIDATA);
    let both = || vec![gave(TMDB, &["heist", "harbor"])];
    let cases = [
        Case {
            what: "a tag of ours that no source gives any more goes",
            held: vec![heist.clone(), harbor.clone()],
            tags: &["heist", "harbor"],
            answers: vec![gave(TMDB, &["harbor"])],
            entries: vec![harbor.clone()],
            add: &[],
            drop: &["heist"],
        },
        Case {
            what: "a tag of another writer stays",
            held: vec![existing("heist")],
            tags: &["heist"],
            answers: vec![gave(TMDB, &[])],
            entries: vec![],
            add: &[],
            drop: &[],
        },
        Case {
            what: "a source that did not answer keeps its own",
            held: vec![class.clone(), harbor.clone()],
            tags: &["heist film", "harbor"],
            answers: vec![gave(TMDB, &["harbor"]), failed(WIKIDATA)],
            entries: vec![harbor.clone(), class.clone()],
            add: &[],
            drop: &[],
        },
        Case {
            what: "a tag that a person took out stays out",
            held: vec![heist.clone(), harbor.clone()],
            tags: &["harbor"],
            answers: both(),
            entries: vec![removed("heist"), harbor.clone()],
            add: &[],
            drop: &[],
        },
        Case {
            what: "a tag of two sources is also one of TMDb, so the other one was taken out",
            held: vec![of_both("heist"), harbor.clone()],
            tags: &["heist"],
            answers: vec![gave(TMDB, &["heist", "harbor"]), gave(WIKIDATA, &["heist"])],
            entries: vec![of_both("heist"), removed("harbor")],
            add: &[],
            drop: &[],
        },
        Case {
            what: "a file that another program wrote again gets its tags back",
            held: vec![heist.clone(), harbor.clone()],
            tags: &["Favorite"],
            answers: both(),
            entries: vec![heist.clone(), harbor.clone()],
            add: &["heist", "harbor"],
            drop: &[],
        },
        Case {
            what: "a media server that writes TMDb's keywords itself drops the class, and it comes back",
            held: vec![harbor.clone(), class.clone()],
            tags: &["harbor"],
            answers: vec![gave(TMDB, &["harbor"]), gave(WIKIDATA, &["heist film"])],
            entries: vec![harbor.clone(), class.clone()],
            add: &["heist film"],
            drop: &[],
        },
        Case {
            what: "a tag from before the fact says nothing about an edit",
            held: vec![existing("harbor"), heist.clone()],
            tags: &["harbor"],
            answers: both(),
            entries: vec![heist.clone(), existing("harbor")],
            add: &["heist"],
            drop: &[],
        },
        Case {
            what: "a tag that a person put back is theirs",
            held: vec![removed("heist"), harbor.clone()],
            tags: &["harbor", "Heist"],
            answers: both(),
            entries: vec![existing("heist"), harbor.clone()],
            add: &[],
            drop: &[],
        },
        Case {
            what: "the first answer keeps the tags that are there, and two cases are one keyword",
            held: vec![],
            tags: &["HEIST"],
            answers: vec![gave(TMDB, &["heist", "harbor\u{7} town", "Heist", " "])],
            entries: vec![existing("heist"), keyword("harbor town", TMDB)],
            add: &["harbor town"],
            drop: &[],
        },
    ];
    for case in cases {
        let want = Merge {
            entries: case.entries,
            add: texts(case.add),
            drop: texts(case.drop),
        };
        assert_eq!(
            Merge::of(&case.held, &texts(case.tags), &case.answers),
            want,
            "{}",
            case.what
        );
    }
}

#[test]
fn a_tag_that_is_about_to_change_is_pending() {
    let held = vec![keyword("heist", TMDB), keyword("Harbor", TMDB)];
    let merge = Merge {
        entries: vec![keyword("harbor", TMDB)],
        add: texts(&["harbor"]),
        drop: texts(&["heist"]),
    };
    let pending = |name| Keyword {
        pending: true,
        ..keyword(name, TMDB)
    };
    assert_eq!(merge.pending(&held), [pending("heist"), pending("harbor")]);
}

#[test]
fn every_recorded_text_makes_the_same_line() {
    for recorded in crate::facts::recorded::names().titles {
        assert_eq!(
            one_line(&recorded.text),
            recorded.one_line,
            "{:?}",
            recorded.text
        );
    }
}
