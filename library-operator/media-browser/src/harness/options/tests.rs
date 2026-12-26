use super::*;

fn args(line: &str) -> Vec<String> {
    line.split_whitespace().map(str::to_string).collect()
}

#[test]
fn no_flags_is_a_run_with_the_defaults() {
    assert_eq!(
        Options::parse(Vec::new()),
        Ok(Invocation::Run(Box::default()))
    );
}

#[test]
fn the_default_size_is_1920x1080_and_the_cache_is_off() {
    let options = Options::default();
    assert_eq!(options.size, (1920, 1080));
    assert_eq!(options.cache_dir, None);
    assert_eq!(options.cache_budget, None);
}

#[test]
fn help_stops_the_parse() {
    assert_eq!(Options::parse(args("--help")), Ok(Invocation::Help));
    assert_eq!(
        Options::parse(args("--size 800x600 --help")),
        Ok(Invocation::Help)
    );
}

#[test]
fn help_names_the_art_cache_directory() {
    assert!(HELP.contains("--cache-dir PATH"));
    assert!(HELP.contains("--cache-budget BYTES"));
}

#[test]
fn an_unknown_flag_is_an_error() {
    assert_eq!(
        Options::parse(args("--posters")),
        Err("unknown flag --posters".to_string())
    );
}

#[test]
fn a_stats_flag_without_its_value_is_an_error() {
    assert_eq!(
        Options::parse(args("--stats")),
        Err("--stats needs a value".to_string())
    );
}

#[test]
fn a_cache_directory_without_its_value_is_an_error() {
    assert_eq!(
        Options::parse(args("--cache-dir")),
        Err("--cache-dir needs a value".to_string())
    );
}

#[test]
fn a_cache_budget_without_its_value_is_an_error() {
    assert_eq!(
        Options::parse(args("--cache-budget")),
        Err("--cache-budget needs a value".to_string())
    );
}

#[test]
fn a_cache_budget_that_is_not_a_count_of_bytes_is_an_error() {
    assert_eq!(
        Options::parse(args("--cache-budget 2Gi")),
        Err("bad --cache-budget 2Gi".to_string())
    );
}

#[test]
fn the_cache_budget_lands_in_the_options() {
    let Ok(Invocation::Run(options)) = Options::parse(args("--cache-budget 2013265920")) else {
        panic!("the budget parses");
    };

    assert_eq!(options.cache_budget, Some(2_013_265_920));
}

#[test]
fn the_flags_land_in_the_options() {
    let Ok(Invocation::Run(options)) = Options::parse(args(
        "--script 1.0:p --capture /frames --capture-at 0.5 \
         --stats /stats.json --cache-dir /cache --quit-after 3 --size 1280x720",
    )) else {
        panic!("the flags parse");
    };

    assert_eq!(options.script, vec![(1.0, "p".to_string())]);
    assert_eq!(options.capture_dir, Some(PathBuf::from("/frames")));
    assert_eq!(options.capture_at, vec![0.5]);
    assert_eq!(options.stats, Some(PathBuf::from("/stats.json")));
    assert_eq!(options.cache_dir, Some(PathBuf::from("/cache")));
    assert_eq!(options.quit_after, Some(3.0));
    assert_eq!(options.size, (1280, 720));
}

#[test]
fn the_dialogue_index_stands_beside_the_catalog_unless_a_flag_places_it() {
    let beside = Options::parse(args("--catalog /state/catalog.db")).unwrap();
    let placed = Options::parse(args(
        "--catalog /state/catalog.db --dialogue-index /index/lines.db",
    ))
    .unwrap();
    for (invocation, index) in [(beside, "/state/dialogue.db"), (placed, "/index/lines.db")] {
        let Invocation::Run(options) = invocation else {
            panic!("a run was asked for");
        };
        assert_eq!(options.dialogue_file(), Some(PathBuf::from(index)));
    }
}

#[test]
fn the_last_cache_directory_overrides_the_first() {
    let Ok(Invocation::Run(options)) =
        Options::parse(args("--cache-dir /default --cache-dir /chosen"))
    else {
        panic!("the cache directories parse");
    };

    assert_eq!(options.cache_dir, Some(PathBuf::from("/chosen")));
}

#[test]
fn the_catalog_flags_land_in_the_options() {
    let Ok(Invocation::Run(options)) = Options::parse(args(
        "--catalog /state/state.db --updates http://127.0.0.1:20081 \
         --library-root local/movies=/films --library-root local/series=/shows",
    )) else {
        panic!("the flags parse");
    };

    assert_eq!(options.catalog, Some(PathBuf::from("/state/state.db")));
    assert_eq!(options.updates, Some("http://127.0.0.1:20081".to_string()));
    assert_eq!(
        options.library_roots,
        vec![
            ("local/movies".to_string(), PathBuf::from("/films")),
            ("local/series".to_string(), PathBuf::from("/shows")),
        ]
    );
}

#[test]
fn a_progress_store_has_one_agent() {
    let Ok(Invocation::Run(options)) = Options::parse(args(
        "--progress /progress/database.sqlite --progress-socket /progress/notify.sock",
    )) else {
        panic!("the flags parse");
    };
    assert_eq!(
        options.progress_socket,
        Some(PathBuf::from("/progress/notify.sock"))
    );

    assert_eq!(
        Options::parse(args("--progress-socket /progress/notify.sock")),
        Err("--progress-socket needs --progress".to_string())
    );
    assert_eq!(
        Options::parse(args(
            "--progress /progress/database.sqlite --progress-socket /progress/notify.sock \
             --progress-updates http://127.0.0.1:20091",
        )),
        Err("--progress-socket and --progress-updates exclude each other".to_string())
    );
}

#[test]
fn a_catalog_has_one_agent() {
    let Ok(Invocation::Run(options)) = Options::parse(args(
        "--catalog /state/database.sqlite --catalog-socket /state/notify.sock",
    )) else {
        panic!("the flags parse");
    };
    assert_eq!(
        options.catalog_socket,
        Some(PathBuf::from("/state/notify.sock"))
    );

    assert_eq!(
        Options::parse(args("--catalog-socket /state/notify.sock")),
        Err("--catalog-socket needs --catalog".to_string())
    );
    assert_eq!(
        Options::parse(args(
            "--catalog /state/database.sqlite --catalog-socket /state/notify.sock \
             --updates http://127.0.0.1:20081",
        )),
        Err("--catalog-socket and --updates exclude each other".to_string())
    );
}

#[test]
fn the_catalog_flags_are_all_optional() {
    let Ok(Invocation::Run(options)) = Options::parse(Vec::new()) else {
        panic!("no flags parse");
    };

    assert_eq!(options.catalog, None);
    assert_eq!(options.updates, None);
    assert!(options.library_roots.is_empty());
}

#[test]
fn a_stream_or_a_volume_without_a_catalog_is_an_error() {
    assert_eq!(
        Options::parse(args("--updates http://127.0.0.1:20081")),
        Err("--updates needs --catalog".to_string())
    );
    assert_eq!(
        Options::parse(args("--library-root local/movies=/films")),
        Err("--library-root needs --catalog".to_string())
    );
}

#[test]
fn a_library_root_is_a_name_and_a_path_around_an_equals() {
    assert_eq!(
        parse_root("local/movies=/films"),
        Ok(("local/movies".to_string(), PathBuf::from("/films")))
    );
    assert_eq!(
        parse_root("local/movies"),
        Err("bad --library-root local/movies".to_string())
    );
    assert!(parse_root("=/films").is_err());
    assert!(parse_root("local/movies=").is_err());
}

fn environment(pairs: &[(&str, &str)]) -> Options {
    let pairs: Vec<(String, String)> = pairs
        .iter()
        .map(|(name, value)| (name.to_string(), value.to_string()))
        .collect();
    let mut options = Options::default();
    options.read_environment(|name| {
        pairs
            .iter()
            .find(|(set, _)| set == name)
            .map(|(_, value)| value.clone())
    });
    options
}

#[test]
fn an_empty_environment_arms_nothing() {
    let options = environment(&[]);
    assert_eq!(options.window_grace, None);
}

#[test]
fn an_empty_environment_names_no_topic() {
    let options = environment(&[]);
    assert_eq!(options.play_topic, "");
    assert_eq!(options.audience_topic, "");
    assert_eq!(options.plays_topic, "");
    assert_eq!(options.recommendations_topic, "");
    assert_eq!(options.totals_topics, Topics::default());
}

#[test]
fn this_operator_names_all_of_its_topics() {
    let options = environment(&[
        (PLAY_TOPIC, "liken/library/players/house/den/play"),
        (AUDIENCE_TOPIC, "liken/library/players/house/den/audience"),
        (PLAYS_TOPIC, "liken/library/plays/house"),
        (RECOMMENDATIONS_TOPIC, "liken/library/recommendations/house"),
        (CATALOG_TOTALS_TOPIC, "liken/library/catalogs/house/totals"),
        (PROGRESS_TOTALS_TOPIC, "liken/library/progress/house/totals"),
    ]);

    assert_eq!(options.play_topic, "liken/library/players/house/den/play");
    assert_eq!(
        options.audience_topic,
        "liken/library/players/house/den/audience"
    );
    assert_eq!(options.plays_topic, "liken/library/plays/house");
    assert_eq!(
        options.recommendations_topic,
        "liken/library/recommendations/house"
    );
    assert_eq!(
        options.totals_topics,
        Topics {
            catalog: "liken/library/catalogs/house/totals".into(),
            progress: "liken/library/progress/house/totals".into(),
        }
    );
}

#[test]
fn the_operator_names_the_player_s_preferences() {
    let options = environment(&[(
        crate::tracks::preferences::VARIABLE,
        r#"{"subtitleLanguages":["en"],"subtitles":"on"}"#,
    )]);
    assert_eq!(options.preferences.subtitle_languages, ["en"]);
    assert!(options.preferences.chooses_subtitles());
}

#[test]
fn the_operator_names_the_seasons_and_a_run_without_them_has_none() {
    let options = environment(&[(
        crate::catalog::season::VARIABLE,
        r#"[{"theme":"christmas","name":"Christmas","from":"12-01","to":"12-26"}]"#,
    )]);
    assert_eq!(options.seasons.len(), 1);
    assert_eq!(options.seasons[0].theme, "christmas");
    assert!(environment(&[]).seasons.is_empty());
}

#[test]
fn the_operator_arms_the_watchdog() {
    let options = environment(&[(WINDOW_GRACE, "15")]);
    assert_eq!(options.window_grace, Some(Duration::from_secs(15)));
}

#[test]
fn a_positive_grace_arms_the_watchdog() {
    assert_eq!(grace("15"), Some(Duration::from_secs(15)));
    assert_eq!(grace(" 1.5 "), Some(Duration::from_secs_f64(1.5)));
}

#[test]
fn anything_but_a_positive_grace_leaves_it_off() {
    assert_eq!(grace(""), None);
    assert_eq!(grace("0"), None);
    assert_eq!(grace("-5"), None);
    assert_eq!(grace("soon"), None);
    assert_eq!(grace("inf"), None);
}

#[test]
fn the_operator_arms_the_metrics_listener() {
    let options = environment(&[(METRICS_ADDRESS, "0.0.0.0:9200")]);
    assert_eq!(
        options.metrics_address,
        Some("0.0.0.0:9200".parse().unwrap())
    );
}

#[test]
fn an_empty_environment_serves_no_metrics() {
    assert_eq!(environment(&[]).metrics_address, None);
}

#[test]
fn a_bare_port_listens_on_every_address() {
    assert_eq!(
        metrics_address(":9200"),
        Some("0.0.0.0:9200".parse().unwrap())
    );
}

#[test]
fn anything_but_a_host_and_a_port_serves_no_metrics() {
    assert_eq!(metrics_address(""), None);
    assert_eq!(metrics_address("9200"), None);
    assert_eq!(metrics_address("not-an-address"), None);
}

#[test]
fn a_script_sorts_by_time() {
    assert_eq!(
        parse_script("4.0:o, 1.5:p,0.25:down"),
        Ok(vec![
            (0.25, "down".to_string()),
            (1.5, "p".to_string()),
            (4.0, "o".to_string()),
        ])
    );
}

/// The parser trims each step, so the space bar needs a name of its own.
#[test]
fn a_script_types_a_space_by_name() {
    assert_eq!(
        parse_script("1.0:a,1.1:space,1.2:b"),
        Ok(vec![
            (1.0, "a".to_string()),
            (1.1, " ".to_string()),
            (1.2, "b".to_string()),
        ])
    );
}

#[test]
fn an_empty_script_is_empty() {
    assert_eq!(parse_script(""), Ok(Vec::new()));
    assert_eq!(parse_script(" , "), Ok(Vec::new()));
}

#[test]
fn a_script_step_needs_a_time_and_a_key() {
    assert!(parse_script("p").is_err());
    assert!(parse_script("later:p").is_err());
    assert!(parse_script("1.0:").is_err());
}

#[test]
fn capture_times_sort() {
    assert_eq!(parse_times("3.2, 0.5 ,1"), Ok(vec![0.5, 1.0, 3.2]));
}

#[test]
fn a_capture_time_must_be_a_number() {
    assert_eq!(
        parse_times("0.5,soon"),
        Err("bad capture time soon".to_string())
    );
}

#[test]
fn a_people_file_is_read_and_its_path_is_kept() {
    let dir = tempfile::TempDir::new().unwrap();
    let path = people_file(&dir, r#"[{"name":"first","displayName":"First"}]"#);
    let Ok(Invocation::Run(options)) = Options::parse(args(&format!("--people {path}"))) else {
        panic!("a run");
    };
    assert_eq!(options.people.len(), 1);
    assert_eq!(options.people_file, Some(PathBuf::from(path)));
}

#[test]
fn a_scale_is_one_positive_number_and_the_default_is_the_compositors() {
    let Ok(Invocation::Run(options)) = Options::parse(args("--scale 2")) else {
        panic!("a run");
    };
    assert_eq!(options.scale, Some(2.0));
    assert_eq!(Options::default().scale, None);
    assert_eq!(parse_scale(" 1.5 "), Ok(1.5));
    assert!(parse_scale("0").is_err());
    assert!(parse_scale("big").is_err());
}

#[test]
fn a_size_is_two_numbers_around_an_x() {
    assert_eq!(parse_size("1920x1080"), Ok((1920, 1080)));
    assert_eq!(parse_size(" 640x480 "), Ok((640, 480)));
    assert!(parse_size("1920").is_err());
    assert!(parse_size("widexhigh").is_err());
}

// A Person list on disk, in the shape the browser reads.
fn people_file(dir: &tempfile::TempDir, json: &str) -> String {
    let path = dir.path().join("people.json");
    std::fs::write(&path, json).unwrap();
    path.to_string_lossy().into_owned()
}

#[test]
fn help_names_the_progress_flags() {
    assert!(HELP.contains("--progress PATH"));
    assert!(HELP.contains("--progress-updates URL"));
    assert!(HELP.contains("--people FILE"));
    assert!(HELP.contains("--audience NAMES"));
    assert!(HELP.contains("--print-progress"));
    assert!(HELP.contains("--fault lost:SECONDS"));
}

#[test]
fn the_progress_flags_land_in_the_options() {
    let Ok(Invocation::Run(options)) = Options::parse(args(
        "--catalog /state/state.db --progress /state/progress.db \
         --progress-updates http://127.0.0.1:20091 --print-progress",
    )) else {
        panic!("the flags parse");
    };

    assert_eq!(options.progress, Some(PathBuf::from("/state/progress.db")));
    assert_eq!(
        options.progress_updates,
        Some("http://127.0.0.1:20091".to_string())
    );
    assert!(options.print_progress);
}

#[test]
fn a_progress_flag_without_its_value_is_an_error() {
    assert_eq!(
        Options::parse(args("--progress")),
        Err("--progress needs a value".to_string())
    );
    assert_eq!(
        Options::parse(args("--progress-updates")),
        Err("--progress-updates needs a value".to_string())
    );
}

#[test]
fn a_progress_stream_without_its_file_is_an_error() {
    assert_eq!(
        Options::parse(args("--progress-updates http://127.0.0.1:20091")),
        Err("--progress-updates needs --progress".to_string())
    );
}

#[test]
fn a_print_without_a_catalog_is_an_error() {
    assert_eq!(
        Options::parse(args("--print-progress")),
        Err("--print-progress needs --catalog".to_string())
    );
}

#[test]
fn the_audience_is_a_list_of_names() {
    assert_eq!(parse_audience("first, second"), ["first", "second"]);
    assert_eq!(parse_audience("first,"), ["first"]);
    assert!(parse_audience("").is_empty());
}

#[test]
fn the_audience_lands_in_the_options() {
    let Ok(Invocation::Run(options)) = Options::parse(args("--audience first,second")) else {
        panic!("the audience parses");
    };

    assert_eq!(options.audience, ["first", "second"]);
}

#[test]
fn the_people_file_lands_in_the_options() {
    let dir = tempfile::TempDir::new().unwrap();
    let path = people_file(&dir, r#"[{"name":"first","displayName":"First"}]"#);
    let Ok(Invocation::Run(options)) =
        Options::parse(args(&format!("--people {path} --audience first")))
    else {
        panic!("the people parse");
    };

    assert_eq!(
        options.people,
        [crate::audience::Person {
            name: "first".into(),
            display_name: "First".into(),
            thumbnail: None,
        }]
    );
    assert_eq!(options.audience, ["first"]);
}

#[test]
fn a_people_file_that_is_not_there_is_an_error() {
    let error = Options::parse(args("--people /absent/people.json")).unwrap_err();
    assert!(
        error.starts_with("bad --people /absent/people.json:"),
        "{error}"
    );
}

#[test]
fn a_people_file_that_is_not_a_person_list_is_an_error() {
    let dir = tempfile::TempDir::new().unwrap();
    let path = people_file(&dir, r#"{"name":"first"}"#);
    let error = Options::parse(args(&format!("--people {path}"))).unwrap_err();
    assert!(error.ends_with("the people are not a list"), "{error}");
}

#[test]
fn an_audience_name_the_people_file_does_not_hold_is_an_error() {
    let dir = tempfile::TempDir::new().unwrap();
    let path = people_file(&dir, r#"[{"name":"first"}]"#);

    assert_eq!(
        Options::parse(args(&format!("--people {path} --audience first,second"))),
        Err("no person named second".to_string())
    );
}

#[test]
fn an_audience_with_no_people_file_takes_any_name() {
    let Ok(Invocation::Run(options)) = Options::parse(args("--audience first,second")) else {
        panic!("the audience parses");
    };

    assert_eq!(options.audience, ["first", "second"]);
}
