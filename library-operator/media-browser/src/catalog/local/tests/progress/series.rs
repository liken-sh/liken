// How far the audience got in each series, over a real catalog file and a
// real progress file: the share takes the episodes the catalog holds, and
// the kept copy drops them with the plays when the catalog changes.

use super::*;

// The show with these episodes held.
fn a_show_of(catalog: &Path, episodes: &[(i64, i64)]) {
    a_show(catalog);
    for (season, episode) in episodes {
        let id = format!("episode:{season}:{episode}");
        insert_episode(catalog, SHOWS, &id, SHOW, *season, *episode);
    }
}

fn share(source: &mut dyn Source) -> Option<f32> {
    let people = names(&["first"]);
    source
        .series_reach(&people)
        .get(&(SHOWS.to_string(), SHOW.to_string()))
        .and_then(|reach| reach.shared(&people))
}

#[test]
fn a_series_shares_its_finished_episodes_over_the_episodes_held() {
    let dir = TempDir::new().unwrap();
    let catalog = fixture(&dir);
    let store = progress_fixture(&dir);
    a_show_of(&catalog, &[(1, 1), (1, 2), (1, 3), (1, 4)]);
    show_play(&store, "s01e01", (1320, 1320, 10), (1, 1));
    show_play(&store, "s01e09", (1320, 1320, 20), (1, 9));
    let mut source = source_over(&catalog, store);

    assert_eq!(share(&mut source), Some(0.25));
}

#[test]
fn an_episode_added_to_the_catalog_moves_the_share_on_the_next_read() {
    let dir = TempDir::new().unwrap();
    let catalog = fixture(&dir);
    let store = progress_fixture(&dir);
    a_show_of(&catalog, &[(1, 1)]);
    show_play(&store, "s01e01", (1320, 1320, 10), (1, 1));
    let mut source = source_over(&catalog, store);
    assert_eq!(share(&mut source), Some(1.0));

    insert_episode(&catalog, SHOWS, "episode:1:2", SHOW, 1, 2);

    assert_eq!(share(&mut source), Some(0.5));
}

#[test]
fn a_source_with_no_plays_reaches_no_series() {
    let dir = TempDir::new().unwrap();
    let catalog = fixture(&dir);
    let store = progress_fixture(&dir);
    a_show_of(&catalog, &[(1, 1)]);
    let mut source = source_over(&catalog, store);

    assert!(source.series_reach(&names(&["first"])).is_empty());
}
