// The one request this browser publishes with a body: the play list it
// resolved, on the topic the library operator named. The operator joins
// each path to a claim reference and creates the `Play`, because the
// screen pod holds no API credential.

use serde_json::{Map, Value};

use super::next;
use crate::catalog::{Audio, Identity, Mark, PlayItem, Presentation, Subtitle, Track, Video};
use crate::screens::upnext::Next;

/// The request as bytes. `library` is the catalog's library column,
/// `namespace/name`, and every path is relative to that library's root.
///
/// The slug is the chosen item's, which is the first of the list. The
/// operator folds it into the `Play`'s name. A list that resolved
/// nothing carries an empty slug, and the operator then names the
/// `Play` after the unit alone.
///
/// `people` names who is watching, by `Person` name, and `identity` names
/// the work the progress store keys on. Each is left out where it holds
/// nothing, so a play with no audience and no alias is recorded against
/// the `Player` alone.
///
/// `start` is the second the first item starts at, which a resume carries.
/// It goes out as a decimal string, one of the time forms the player
/// accepts, and the key is left out of a request that starts at the
/// beginning.
///
/// `next` is the work that follows this one. The key is left out of a
/// request whose container ends here.
pub fn payload(
    library: &str,
    items: &[PlayItem],
    people: &[String],
    identity: &Identity,
    start: Option<i64>,
    next: Option<&Next>,
    clock: &str,
) -> Vec<u8> {
    let mut request = Map::new();
    request.insert("clock".into(), Value::from(clock));
    request.insert("library".into(), Value::from(library));
    request.insert(
        "slug".into(),
        Value::from(items.first().map(|item| item.slug.as_str()).unwrap_or("")),
    );
    request.insert(
        "items".into(),
        Value::Array(items.iter().map(one).collect()),
    );
    if !people.is_empty() {
        request.insert(
            "people".into(),
            Value::Array(
                people
                    .iter()
                    .map(|name| Value::from(name.as_str()))
                    .collect(),
            ),
        );
    }
    if !identity.aliases.is_empty() {
        request.insert(
            "aliases".into(),
            Value::Object(
                identity
                    .aliases
                    .iter()
                    .map(|(provider, id)| (provider.clone(), Value::from(id.as_str())))
                    .collect(),
            ),
        );
    }
    for (name, number) in [("season", identity.season), ("episode", identity.episode)] {
        if number != 0 {
            request.insert(name.into(), Value::from(number));
        }
    }
    if let Some(seconds) = start {
        request.insert("start".into(), Value::from(seconds.to_string()));
    }
    if let Some(next) = next {
        request.insert("next".into(), next::value(next));
    }
    Value::Object(request).to_string().into_bytes()
}

// One item: the path of its main file, and the presentation beside it.
fn one(item: &PlayItem) -> Value {
    let mut object = Map::new();
    object.insert("path".into(), Value::from(item.path.as_str()));
    object.insert("presentation".into(), presentation(&item.presentation));
    Value::Object(object)
}

// The presentation, in media-operator's own field names. An empty field
// is left out rather than sent empty, so the object carries what the
// catalog holds and nothing more.
fn presentation(presentation: &Presentation) -> Value {
    let mut object = Map::new();
    for (name, text) in [
        ("type", &presentation.kind),
        ("hint", &presentation.hint),
        ("role", &presentation.role),
        ("title", &presentation.title),
        ("series", &presentation.series),
        ("episodeTitle", &presentation.episode_title),
        ("date", &presentation.date),
        ("art", &presentation.art),
        ("logo", &presentation.logo),
        ("trickplay", &presentation.trickplay),
        ("appearances", &presentation.appearances),
        ("contributors", &presentation.contributors),
    ] {
        if !text.is_empty() {
            object.insert(name.into(), Value::from(text.as_str()));
        }
    }
    for (name, number) in [
        ("season", presentation.season),
        ("episode", presentation.episode),
        ("year", presentation.year),
    ] {
        if number != 0 {
            object.insert(name.into(), Value::from(number));
        }
    }
    if !presentation.marks.is_empty() {
        object.insert(
            "marks".into(),
            Value::Array(presentation.marks.iter().map(mark).collect()),
        );
    }
    if !presentation.subtitles.is_empty() {
        object.insert(
            "subtitles".into(),
            Value::Array(presentation.subtitles.iter().map(subtitle).collect()),
        );
    }
    if !presentation.audio.is_empty() {
        object.insert(
            "audio".into(),
            Value::Array(presentation.audio.iter().map(audio).collect()),
        );
    }
    if !presentation.video.is_empty() {
        object.insert(
            "video".into(),
            Value::Array(presentation.video.iter().map(video).collect()),
        );
    }
    Value::Object(object)
}

// One video stream, in media-operator's own field names: `stream`, the size
// of its frame, and `activeArea` only where the probe measured one. A size
// the probe did not read is zero, so it is left out.
fn video(video: &Video) -> Value {
    let mut object = Map::new();
    object.insert("stream".into(), Value::from(video.stream));
    for (name, number) in [("width", video.width), ("height", video.height)] {
        if number != 0 {
            object.insert(name.into(), Value::from(number));
        }
    }
    if let Some(area) = &video.active_area {
        object.insert(
            "activeArea".into(),
            serde_json::json!({
                "left": area.left,
                "top": area.top,
                "width": area.width,
                "height": area.height,
            }),
        );
    }
    Value::Object(object)
}

// One audio stream, in media-operator's own field names: `stream`, and each
// format fact that ffprobe reported. A text that ffprobe did not report is
// empty in the catalog, and a count it did not report is zero, so each is
// left out.
fn audio(audio: &Audio) -> Value {
    let mut object = Map::new();
    object.insert("stream".into(), Value::from(audio.stream));
    for (name, text) in [
        ("codec", &audio.codec),
        ("profile", &audio.profile),
        ("layout", &audio.layout),
    ] {
        if !text.is_empty() {
            object.insert(name.into(), Value::from(text.as_str()));
        }
    }
    if audio.channels != 0 {
        object.insert("channels".into(), Value::from(audio.channels));
    }
    Value::Object(object)
}

// One subtitle track, in media-operator's own field names: `stream` or
// `file`, `events` only where the probe read a count, and `image` only for
// an image track the probe measured.
fn subtitle(subtitle: &Subtitle) -> Value {
    let mut object = Map::new();
    match &subtitle.track {
        Track::Stream(index) => object.insert("stream".into(), Value::from(*index)),
        Track::File(name) => object.insert("file".into(), Value::from(name.as_str())),
    };
    if let Some(events) = subtitle.events {
        object.insert("events".into(), Value::from(events));
    }
    if let Some(image) = &subtitle.image {
        object.insert(
            "image".into(),
            serde_json::json!({
                "canvasHeight": image.canvas_height,
                "lineHeight": image.line_height,
                "inkBottom": image.ink_bottom,
            }),
        );
    }
    Value::Object(object)
}

// One span, in media-operator's own field names: the two ends in seconds
// from the start of the file, and each end left out where the file's own
// start or end is the end of the span.
fn mark(mark: &Mark) -> Value {
    let mut object = Map::new();
    object.insert("kind".into(), Value::from(mark.kind.as_str()));
    for (name, end) in [("start", mark.start), ("end", mark.end)] {
        if let Some(milliseconds) = end {
            object.insert(name.into(), Value::from(milliseconds as f64 / 1000.0));
        }
    }
    if !mark.source.is_empty() {
        object.insert("source".into(), Value::from(mark.source.as_str()));
    }
    Value::Object(object)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::{ActiveArea, SubtitleImage};

    fn movie() -> PlayItem {
        PlayItem {
            path: "Some Film (1999)/Some Film (1999).mkv".into(),
            slug: "some-film-1999".into(),
            start: Some(0),
            presentation: Presentation {
                kind: "video".into(),
                hint: "movie".into(),
                title: "Some Film".into(),
                year: 1999,
                art: "Some Film (1999)/poster.jpg".into(),
                trickplay: "Some Film (1999)/Some Film (1999).trickplay".into(),
                ..Presentation::default()
            },
        }
    }

    fn decoded(library: &str, items: &[PlayItem]) -> Value {
        serde_json::from_slice(&payload(
            library,
            items,
            &[],
            &Identity::default(),
            None,
            None,
            "test-clock",
        ))
        .expect("the request is JSON")
    }

    #[test]
    fn a_movie_request_carries_the_library_the_path_and_the_presentation() {
        assert_eq!(
            decoded("default/films", &[movie()]),
            serde_json::json!({
                "clock": "test-clock",
                "library": "default/films",
                "slug": "some-film-1999",
                "items": [{
                    "path": "Some Film (1999)/Some Film (1999).mkv",
                    "presentation": {
                        "type": "video",
                        "hint": "movie",
                        "title": "Some Film",
                        "year": 1999,
                        "art": "Some Film (1999)/poster.jpg",
                        "trickplay": "Some Film (1999)/Some Film (1999).trickplay",
                    },
                }],
            })
        );
    }

    /// A film the appearances fact found faces in names its spans file and
    /// the library's .contributors directory, as paths under the root.
    #[test]
    fn a_request_carries_the_spans_file_and_the_contributors() {
        let mut item = movie();
        item.presentation.appearances =
            "Some Film (1999)/.liken/appearances/Some Film (1999).mkv.spans.json".into();
        item.presentation.contributors = ".contributors".into();
        let presentation = &decoded("default/films", &[item])["items"][0]["presentation"];
        assert_eq!(
            presentation["appearances"],
            "Some Film (1999)/.liken/appearances/Some Film (1999).mkv.spans.json"
        );
        assert_eq!(presentation["contributors"], ".contributors");
    }

    /// A title with a logo names it as a path under the root, so the
    /// player's header draws the logo in place of the title. The
    /// movie above has none, and its request carries no `logo` key.
    #[test]
    fn a_request_carries_the_logo() {
        let mut item = movie();
        item.presentation.logo = "Some Film (1999)/clearlogo.png".into();
        let presentation = &decoded("default/films", &[item])["items"][0]["presentation"];
        assert_eq!(presentation["logo"], "Some Film (1999)/clearlogo.png");
    }

    /// A trailer names the part it plays in the work, and the request
    /// carries that word beside the title's own fields.
    #[test]
    fn a_trailer_request_names_the_role() {
        let mut item = movie();
        item.presentation.role = "trailer".into();
        item.presentation.trickplay = String::new();

        assert_eq!(
            decoded("default/films", &[item])["items"][0]["presentation"],
            serde_json::json!({
                "type": "video",
                "hint": "movie",
                "role": "trailer",
                "title": "Some Film",
                "year": 1999,
                "art": "Some Film (1999)/poster.jpg",
            })
        );
    }

    #[test]
    fn an_episode_request_carries_the_series_the_numbers_and_the_date() {
        let item = PlayItem {
            path: "Show/S01/Show S01E02.mkv".into(),
            slug: "show-s01e02".into(),
            start: Some(0),
            presentation: Presentation {
                kind: "video".into(),
                hint: "series".into(),
                series: "Show".into(),
                season: 1,
                episode: 2,
                episode_title: "The Second".into(),
                date: "2004-09-22".into(),
                ..Presentation::default()
            },
        };

        assert_eq!(
            decoded("default/shows", &[item])["items"][0]["presentation"],
            serde_json::json!({
                "type": "video",
                "hint": "series",
                "series": "Show",
                "season": 1,
                "episode": 2,
                "episodeTitle": "The Second",
                "date": "2004-09-22",
            })
        );
    }

    /// Every candidate span travels in the order the catalog holds them,
    /// in seconds, with an open end left out rather than sent as zero.
    #[test]
    fn a_request_carries_every_mark_of_the_file_in_seconds() {
        let mut item = movie();
        item.presentation.marks = vec![
            Mark {
                kind: "intro".into(),
                start: None,
                end: Some(107_000),
                source: "theintrodb".into(),
            },
            Mark {
                kind: "intro".into(),
                start: Some(7_007),
                end: Some(106_482),
                source: "theintrodb".into(),
            },
            Mark {
                kind: "credits".into(),
                start: Some(3_253_000),
                end: None,
                source: String::new(),
            },
        ];

        assert_eq!(
            decoded("default/films", &[item])["items"][0]["presentation"]["marks"],
            serde_json::json!([
                {"kind": "intro", "end": 107.0, "source": "theintrodb"},
                {"kind": "intro", "start": 7.007, "end": 106.482, "source": "theintrodb"},
                {"kind": "credits", "start": 3253.0},
            ])
        );
    }

    /// Each subtitle track travels by its stream index or its file name,
    /// with a count of zero sent as zero and no count left out. An image
    /// track carries its measurement in `image`, and a track with none
    /// carries no `image`.
    #[test]
    fn a_request_carries_every_subtitle_track_of_the_file() {
        let mut item = movie();
        item.presentation.subtitles = vec![
            Subtitle {
                track: Track::Stream(3),
                events: Some(22),
                image: None,
            },
            Subtitle {
                track: Track::Stream(4),
                events: Some(0),
                image: None,
            },
            Subtitle {
                track: Track::File("Some Film (1999).en.hi.srt".into()),
                events: Some(1054),
                image: None,
            },
            Subtitle {
                track: Track::Stream(5),
                events: None,
                image: None,
            },
            Subtitle {
                track: Track::Stream(6),
                events: Some(1382),
                image: Some(SubtitleImage {
                    canvas_height: 1080,
                    line_height: 61,
                    ink_bottom: 918,
                }),
            },
        ];

        assert_eq!(
            decoded("default/films", &[item])["items"][0]["presentation"]["subtitles"],
            serde_json::json!([
                {"stream": 3, "events": 22},
                {"stream": 4, "events": 0},
                {"file": "Some Film (1999).en.hi.srt", "events": 1054},
                {"stream": 5},
                {"stream": 6, "events": 1382,
                 "image": {"canvasHeight": 1080, "lineHeight": 61, "inkBottom": 918}},
            ])
        );
    }

    /// Each video stream travels by its stream index with its frame, and
    /// with its active area where the probe measured one.
    #[test]
    fn a_request_carries_the_active_area_of_every_video_stream_of_the_file() {
        let mut item = movie();
        item.presentation.video = vec![
            Video {
                stream: 0,
                width: 1920,
                height: 1080,
                active_area: Some(ActiveArea {
                    left: 0,
                    top: 131,
                    width: 1920,
                    height: 817,
                }),
            },
            Video {
                stream: 1,
                width: 1920,
                height: 1080,
                active_area: None,
            },
        ];

        assert_eq!(
            decoded("default/films", &[item])["items"][0]["presentation"]["video"],
            serde_json::json!([
                {"stream": 0, "width": 1920, "height": 1080,
                 "activeArea": {"left": 0, "top": 131, "width": 1920, "height": 817}},
                {"stream": 1, "width": 1920, "height": 1080},
            ])
        );
    }

    /// An item with no video streams carries no `video` key.
    #[test]
    fn a_request_without_video_streams_leaves_the_list_out() {
        let presentation = &decoded("default/films", &[movie()])["items"][0]["presentation"];
        assert!(presentation.get("video").is_none(), "{presentation}");
    }

    /// Each audio stream travels by its stream index with the format facts
    /// that ffprobe reported, and a fact it did not report is left out.
    #[test]
    fn a_request_carries_the_format_of_every_audio_stream_of_the_file() {
        let mut item = movie();
        item.presentation.audio = vec![
            Audio {
                stream: 1,
                codec: "eac3".into(),
                profile: "Dolby Digital Plus + Dolby Atmos".into(),
                channels: 6,
                layout: "5.1(side)".into(),
            },
            Audio {
                stream: 2,
                codec: "aac".into(),
                profile: String::new(),
                channels: 2,
                layout: String::new(),
            },
            Audio {
                stream: 3,
                ..Audio::default()
            },
        ];

        assert_eq!(
            decoded("default/films", &[item])["items"][0]["presentation"]["audio"],
            serde_json::json!([
                {"stream": 1, "codec": "eac3", "profile": "Dolby Digital Plus + Dolby Atmos",
                 "channels": 6, "layout": "5.1(side)"},
                {"stream": 2, "codec": "aac", "channels": 2},
                {"stream": 3},
            ])
        );
    }

    #[test]
    fn an_empty_field_is_left_out_of_the_request() {
        assert_eq!(
            decoded(
                "default/films",
                &[PlayItem {
                    path: "film.mkv".into(),
                    slug: String::new(),
                    start: Some(0),
                    presentation: Presentation::default(),
                }]
            )["items"][0]["presentation"],
            serde_json::json!({})
        );
    }

    // The request as the browser publishes it for an audience and a work it
    // named.
    fn recorded(people: &[&str], identity: &Identity) -> Value {
        let people: Vec<String> = people.iter().map(|name| (*name).to_string()).collect();
        serde_json::from_slice(&payload(
            "default/films",
            &[movie()],
            &people,
            identity,
            None,
            None,
            "test-clock",
        ))
        .expect("the request is JSON")
    }

    fn named(aliases: &[(&str, &str)], numbers: (i64, i64)) -> Identity {
        Identity {
            aliases: aliases
                .iter()
                .map(|(provider, id)| ((*provider).to_string(), (*id).to_string()))
                .collect(),
            season: numbers.0,
            episode: numbers.1,
        }
    }

    #[test]
    fn a_request_names_the_people_watching() {
        assert_eq!(
            recorded(&["first", "second"], &Identity::default())["people"],
            serde_json::json!(["first", "second"])
        );
    }

    #[test]
    fn a_request_names_the_work_at_every_provider() {
        assert_eq!(
            recorded(
                &[],
                &named(&[("tmdb", "7001"), ("path", "some-film-1999")], (0, 0))
            )["aliases"],
            serde_json::json!({"tmdb": "7001", "path": "some-film-1999"})
        );
    }

    #[test]
    fn an_episode_request_names_the_two_aired_numbers() {
        let request = recorded(&[], &named(&[("tvdb", "8001")], (2, 5)));

        assert_eq!(request["season"], 2);
        assert_eq!(request["episode"], 5);
    }

    #[test]
    fn a_request_with_no_audience_and_no_work_carries_neither() {
        let request = recorded(&[], &Identity::default());

        assert_eq!(request.get("people"), None);
        assert_eq!(request.get("aliases"), None);
        assert_eq!(request.get("season"), None);
        assert_eq!(request.get("episode"), None);
    }

    // The request as the browser publishes it for a play that starts where
    // the audience left the work.
    fn resumed(start: Option<i64>) -> Value {
        serde_json::from_slice(&payload(
            "default/films",
            &[movie()],
            &[],
            &Identity::default(),
            start,
            None,
            "test-clock",
        ))
        .expect("the request is JSON")
    }

    #[test]
    fn a_resume_names_the_second_the_film_starts_at() {
        assert_eq!(resumed(Some(1_337))["start"], "1337");
    }

    #[test]
    fn a_play_from_the_beginning_names_no_second() {
        assert_eq!(resumed(None).get("start"), None);
    }

    #[test]
    fn a_request_keeps_the_order_the_catalog_answered() {
        let mut second = movie();
        second.path = "Later.mkv".into();
        let request = decoded("default/films", &[movie(), second]);

        assert_eq!(
            request["items"][0]["path"],
            "Some Film (1999)/Some Film (1999).mkv"
        );
        assert_eq!(request["items"][1]["path"], "Later.mkv");
    }
}
