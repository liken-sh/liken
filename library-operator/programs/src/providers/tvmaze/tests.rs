use serde_json::json;
use volume::names::Kind;

use super::*;
use crate::facts::testing::Rig;

fn tvmaze() -> (Rig, TvMaze) {
    let rig = Rig::new(Kind::Series);
    let tvmaze = TvMaze::new(&rig.work().access, &BLOCK.account());
    (rig, tvmaze)
}

#[test]
fn a_show_is_found_by_an_id_of_another_database() {
    let (rig, tvmaze) = tvmaze();
    rig.answer(
        "/lookup/shows?imdb=tt7000007",
        &json!({"id": 9001, "name": "Pine Hollow", "premiered": "1990-04-08", "runtime": null, "averageRuntime": 47,
            "genres": ["Mystery"], "summary": "<p>A town.</p>", "network": null, "webChannel": {"name": "Harbour"}}),
    );
    let show = tvmaze.lookup("imdb", "tt7000007").unwrap().unwrap();
    assert_eq!((show.id, show.runtime, show.average_runtime), (9001, 0, 47));
    assert_eq!(
        (show.network, show.web_channel.unwrap().name),
        (None, "Harbour".to_owned())
    );
    assert_eq!(tvmaze.lookup("thetvdb", "1").unwrap(), None);
    rig.answer_with("/lookup/shows", 500, b"down");
    assert!(tvmaze.lookup("thetvdb", "1").is_err());
}

#[test]
fn the_people_and_the_pictures_of_a_show() {
    let (rig, tvmaze) = tvmaze();
    rig.answer("/shows/1/cast", &json!([{"person": {"name": "Nora Vance", "image": null}, "character": {"name": "Captain"}}]));
    rig.answer(
        "/shows/1/crew",
        &json!([{"type": "Creator", "person": {"name": "Mira Solberg"}}]),
    );
    rig.answer(
        "/shows/1/images",
        &json!([{"type": "poster", "main": true, "resolutions": {"original": {"url": "https://pictures.example/1.jpg"}}}]),
    );
    let cast = tvmaze.cast(1).unwrap();
    assert_eq!(
        (
            cast[0].person.name.as_str(),
            cast[0].person.image.original.as_str(),
            cast[0].character.name.as_str()
        ),
        ("Nora Vance", "", "Captain")
    );
    assert_eq!(tvmaze.crew(1).unwrap()[0].kind, "Creator");
    let images = tvmaze.images(1).unwrap();
    assert_eq!(
        (images[0].main, images[0].resolutions.original.url.as_str()),
        (true, "https://pictures.example/1.jpg")
    );
}
