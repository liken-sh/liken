//! The records of the ledgers. The order of the fields is the order in the file.

use std::collections::BTreeMap;

use super::{Ids, Names};
use crate::time::Time;
use crate::yaml::record;

record! {
    /// One `.liken/<fact>.yaml`. Each fact writes the list that is its own, and
    /// the attempts.
    Ledger {
        /// What the identity fact and the facts that write a file found.
        items: Vec<Item> = "items",
        /// The credited people of a title. The credits fact writes it.
        credits: Vec<Credit> = "credits",
        /// The other titles of the title, for the search.
        alternate_titles: Vec<AlternateTitle> = "titles",
        /// The keywords of the title, for the theme score.
        keywords: Vec<Keyword> = "keywords",
        /// When each video file arrived. The arrival fact writes it.
        files: Vec<Arrival> = "files",
        /// What ffprobe found in each file. The probe fact writes it.
        probes: Vec<Probe> = "probes",
        /// The trailers that the providers named.
        trailers: Vec<Trailer> = "trailers",
        /// The trailer file that the trailerfile fact pulled.
        trailer_file: Option<TrailerFile> = "trailerfile",
        /// The introductions, recaps, and credits of each file.
        marks: Vec<Mark> = "marks",
        /// Which credited people are in each video file.
        appearances: Vec<Appearances> = "appearances",
        /// How much color each video file has.
        colors: Vec<Color> = "colors",
        /// The texts of what is said in each video file.
        dialogue: Vec<Dialogue> = "dialogue",
        /// The people who may have died lately. Only `.contributors/` has it.
        deaths: Vec<Death> = "deaths",
        attempts: Vec<Attempt> = "attempts",
    }
}

record! {
    /// One answer of a fact.
    Item {
        /// The entry it is about: the name of a file, a path below the folder, or
        /// `.` for the folder's own title.
        path: String = always "path",
        /// Who answered. `existing` is a file that another tool had written.
        provider: Names = "provider",
        id: Ids = "id",
        reason: String = "reason",
        /// The link that the bytes of a file came from.
        source: String = "source",
        /// The hash of the elements that the fact left in the `.nfo` file. With
        /// another hash there, another writer changed them.
        wrote: String = "wrote",
        written: Time = "written",
        candidates: Vec<Candidate> = "candidates",
        /// The season mapping that the fact asked under when it wrote the file.
        show: String = "show",
        /// The score that a rating fact got.
        rating: Option<Rating> = "rating",
        /// The tagline that the tagline fact got.
        tagline: String = "tagline",
    }
}

record! {
    /// A title that could be the right one, and what of it matched.
    Candidate {
        id: Ids = always "id",
        title: String = always "title",
        year: i64 = "year",
        receipt: BTreeMap<String, String> = "receipt",
    }
}

record! {
    Rating {
        value: f64 = always "value",
        votes: i64 = "votes",
    }
}

record! {
    /// One line of the credits of a title.
    Credit {
        name: String = always "name",
        /// `actor`, `director`, or `writer`.
        part: String = "part",
        /// The character that an actor plays.
        role: String = "role",
        order: i64 = always "order",
        /// The directory of the person, relative to the root of the library.
        contributor: String = "contributor",
    }
}

record! {
    AlternateTitle {
        title: String = always "title",
        region: String = "region",
        language: String = "language",
        original: bool = "original",
    }
}

record! {
    Keyword {
        name: String = always "name",
        provider: Names = always "provider",
        /// It was in the `.nfo` file before the fact wrote there.
        existing: bool = "existing",
        /// Somebody took it out of the `.nfo` file.
        removed: bool = "removed",
        /// The fact is about to write it to the `.nfo` file.
        pending: bool = "pending",
    }
}

record! {
    Arrival {
        path: String = always "path",
        at: Time = always "at",
    }
}

record! {
    /// What ffprobe found in a file.
    Probe {
        path: String = always "path",
        at: Time = always "at",
        /// The modification time of the file, in seconds since 1970.
        modified: i64 = always "modified",
        size: i64 = always "size",
        container: String = always "container",
        /// In seconds.
        duration: f64 = always "duration",
        bitrate: i64 = always "bitrate",
        streams: Vec<Stream> = always "streams",
        chapters: Vec<Chapter> = "chapters",
        /// When somebody speaks, by the cues of a subtitle track.
        dialogue: Option<Speech> = "dialogue",
        events: Option<i64> = "events",
        /// The events of each subtitle stream are counted.
        counted: bool = "counted",
        /// The images of each subtitle stream are measured.
        measured: bool = "measured",
        /// The version of that measurement.
        measurement: i64 = "measurement",
        active_area_measurement: i64 = "activeAreaMeasurement",
        /// When this file took the place of another one at its path.
        replaced: Time = "replaced",
    }
}

record! {
    Stream {
        /// `video`, `audio`, or `subtitle`.
        kind: String = always "kind",
        codec: String = always "codec",
        profile: String = "profile",
        width: i64 = "width",
        height: i64 = "height",
        depth: i64 = "depth",
        frame_rate: String = "frameRate",
        color: StreamColor = "color",
        dolby_vision: bool = "dolbyVision",
        channels: i64 = "channels",
        layout: String = "layout",
        sample_rate: i64 = "sampleRate",
        bitrate: i64 = "bitrate",
        language: String = "language",
        title: String = "title",
        default: bool = "default",
        forced: bool = "forced",
        events: Option<i64> = "events",
        image: Option<Image> = "image",
        active_area: Option<ActiveArea> = "activeArea",
    }
}

record! {
    StreamColor {
        primaries: String = "primaries",
        transfer: String = "transfer",
        space: String = "space",
    }
}

record! {
    /// How large the text of an image subtitle is.
    Image {
        canvas_height: i64 = always "canvasHeight",
        line_height: i64 = always "lineHeight",
        ink_bottom: i64 = always "inkBottom",
    }
}

record! {
    /// The part of a picture without the black bars.
    ActiveArea {
        left: i64 = always "left",
        top: i64 = always "top",
        width: i64 = always "width",
        height: i64 = always "height",
    }
}

record! {
    Chapter {
        start: f64 = always "start",
        end: f64 = always "end",
        title: String = "title",
    }
}

record! {
    /// The first and the last moment of speech, and the long pauses between, in
    /// milliseconds.
    Speech {
        first: i64 = always "first",
        last: i64 = always "last",
        gaps: Vec<Span> = "gaps",
    }
}

record! {
    /// A part of a video, in milliseconds.
    Span {
        start: i64 = always "start",
        end: i64 = always "end",
    }
}

record! {
    Trailer {
        path: String = always "path",
        provider: String = always "provider",
        key: String = always "key",
        site: String = always "site",
        url: String = always "url",
        name: String = always "name",
        kind: String = always "kind",
        language: String = "language",
        official: bool = "official",
        /// A date, as in `2026-05-01`.
        published: String = "published",
        resolution: i64 = "resolution",
        score: i64 = always "score",
        reason: String = "reason",
    }
}

record! {
    TrailerFile {
        provider: String = always "provider",
        key: String = always "key",
        url: String = always "url",
        file: String = always "file",
        height: i64 = "height",
        size: i64 = "size",
        at: Time = always "at",
    }
}

record! {
    /// An introduction, a recap, or the credits of a file, in milliseconds.
    Mark {
        path: String = always "path",
        kind: String = always "kind",
        start: Option<i64> = "start",
        end: Option<i64> = "end",
        source: String = always "source",
    }
}

record! {
    /// Which credited people are in a video, and what the answer depends on.
    Appearances {
        path: String = always "path",
        /// The size of the file that the faces came from.
        size: i64 = always "size",
        embedder: Model = always "embedder",
        threshold: f32 = always "threshold",
        margin: f32 = always "margin",
        /// The people that the faces were compared with, in billing order.
        gallery: Vec<GalleryPerson> = always "gallery",
        /// The people without a headshot, or without a face in it.
        unmatched: Vec<GalleryPerson> = "unmatched",
        named: Named = always "named",
        /// How many different people the faces name.
        people: i64 = always "people",
        /// The last part of the video without a face, in milliseconds.
        faceless: Option<Span> = "faceless",
    }
}

record! {
    Model flow {
        name: String = always "name",
        sha256: String = always "sha256",
    }
}

record! {
    GalleryPerson flow {
        contributor: String = always "contributor",
        name: String = always "name",
        headshot: String = always "headshot",
        sha256: String = "sha256",
    }
}

record! {
    /// How many faces got a name from a headshot, and how many from other faces
    /// of the film.
    Named flow {
        headshot: i64 = always "headshot",
        film: i64 = always "film",
    }
}

record! {
    Color {
        path: String = always "path",
        /// The modification time of the tiles, in seconds since 1970.
        tiles: i64 = always "tiles",
        measurement: i64 = always "measurement",
        pictures: i64 = always "pictures",
        /// How many of the pictures have no color.
        colorless: i64 = always "colorless",
        at: Time = always "at",
    }
}

record! {
    /// A text of what is said in a video.
    Dialogue {
        path: String = always "path",
        language: String = "language",
        text: String = always "text",
        source: String = always "source",
        modified: i64 = always "modified",
        lines: i64 = always "lines",
        at: Time = always "at",
        /// The version of the words that the themes were counted with.
        vocabulary: i64 = always "vocabulary",
        themes: BTreeMap<String, Spread> = "themes",
    }
}

record! {
    /// How often the words of a theme are said.
    Spread {
        lines: i64 = always "lines",
        /// In how many tenths of the video.
        tenths: i64 = always "tenths",
    }
}

record! {
    Death {
        contributor: String = always "contributor",
        died: String = always "died",
    }
}

record! {
    /// The last time that a fact tried an entry.
    Attempt {
        path: String = always "path",
        at: Time = always "at",
        result: String = always "result",
        provider: Names = "provider",
        /// The time of the dataset file that answered.
        dataset_modified: Time = "datasetModified",
        /// Why it failed, in the words of the tool that refused.
        reason: String = "reason",
        /// The season mapping that the fact asked under.
        show: String = "show",
        /// The languages with an answer, found or not.
        languages: Vec<String> = "languages",
        /// The version of the tone mapping that made the tiles.
        tone_mapping: i64 = "toneMapping",
    }
}
