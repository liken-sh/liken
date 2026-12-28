// How dark the strokes of small text are on a pale page, in the pixels that a
// run draws. The renderer blends the edge of a letter in linear light, which
// makes a thin dark stroke on a pale ground paler than its ink, so the
// contrast of the ink alone says too little.
//
// The measure is the mean contrast ratio of the inked pixels of one line with
// the page under them. The page is the median luminance of the line's box,
// because letters cover well under half of it. A pixel is inked where its
// ratio to the page is 1.5 or more, which leaves out the page's dither and
// the faintest edge of a letter.

use iced_winit::core::Color;

use super::*;

// The box of one kind of text on the film's page, in the pixels of a frame of
// 1920 by 1080, and the least contrast its strokes may have. Each floor is
// between the most that the regular face in the inks of a card draws on any of
// these pages and the least that the page's own pens draw. The parts are
// italic, and only their ink is darker.
struct Kind {
    name: &'static str,
    across: (u32, u32),
    down: (u32, u32),
    floor: f32,
}

const KINDS: [Kind; 6] = [
    kind("facts", (96, 796), (169, 202), 6.0),
    kind("plot", (96, 796), (251, 383), 7.2),
    kind("status", (96, 796), (500, 529), 5.7),
    kind("heading", (96, 200), (559, 588), 5.4),
    kind("name", (96, 382), (812, 838), 6.6),
    kind("part", (96, 382), (840, 866), 4.9),
];

const fn kind(name: &'static str, across: (u32, u32), down: (u32, u32), floor: f32) -> Kind {
    Kind {
        name,
        across,
        down,
        floor,
    }
}

// The left edge of a film's art, which gives the page its color.
const EDGES: [(&str, [u8; 3]); 6] = [
    ("cream", [214, 203, 172]),
    ("sky", [165, 205, 235]),
    ("rose", [235, 180, 185]),
    ("mint", [170, 225, 185]),
    ("lilac", [205, 185, 235]),
    ("gray", [205, 205, 205]),
];

#[test]
fn small_text_on_a_pale_page_draws_strokes_a_person_can_read() {
    for (hue, edge) in EDGES {
        let page = film_over(hue, edge);
        for kind in &KINDS {
            let (name, floor) = (kind.name, kind.floor);
            let drawn = stroke_contrast(&page, kind);
            assert!(drawn >= floor, "{hue}, {name}: {drawn:.2} under {floor}");
        }
    }
}

fn luminance(pixel: &image::Rgb<u8>) -> f32 {
    let [red, green, blue] = pixel.0;
    Color::from_rgb8(red, green, blue).relative_luminance()
}

fn stroke_contrast(page: &image::RgbImage, kind: &Kind) -> f32 {
    let mut lights: Vec<f32> = (kind.down.0..kind.down.1)
        .flat_map(|y| (kind.across.0..kind.across.1).map(move |x| (x, y)))
        .map(|(x, y)| luminance(page.get_pixel(x, y)))
        .collect();
    lights.sort_by(f32::total_cmp);
    let ground = lights[lights.len() / 2];
    let inked: Vec<f32> = lights
        .iter()
        .map(|light| (ground.max(*light) + 0.05) / (ground.min(*light) + 0.05))
        .filter(|contrast| *contrast >= 1.5)
        .collect();
    inked.iter().sum::<f32>() / inked.len().max(1) as f32
}

// The page of a film whose backdrop is this color from edge to edge, as one
// run of the browser draws it.
fn film_over(hue: &str, edge: [u8; 3]) -> image::RgbImage {
    let dir = workspace(&format!("strokes-{hue}"));
    let frames = dir.join("frames");
    let (database, volume) = fixture(&dir);
    image::RgbImage::from_pixel(640, 360, image::Rgb(edge))
        .save(volume.join("backdrop.jpg"))
        .expect("write the pale backdrop");
    let body = serde_json::json!({
        "plot": "A cartographer returns to the harbor town that she left as a girl and finds \
                 that every map in the archive shows a street nobody remembers. She walks it \
                 each night with a retired lamplighter, and the houses there know her name.",
        "tagline": "Every street remembers who walked it.",
        "contentRating": "PG",
        "genres": ["Mystery", "Drama"],
    });
    let connection = rusqlite::Connection::open(&database).expect("open the fixture database");
    connection
        .execute("UPDATE movies SET body = ?", (body.to_string(),))
        .expect("give the film its words");
    for (billing, name, role) in [(0, "Ada Coppice", "Ines"), (1, "Bram Okonjo", "The Clerk")] {
        connection
            .execute(
                "INSERT INTO credits (library, item, billing, name, part, role) \
                 VALUES ('drill/films', 'movie:path:one', ?, ?, 'actor', ?)",
                (billing, name, role),
            )
            .expect("credit the cast");
    }

    let run = headless(
        &dir,
        &[
            "--catalog",
            &text(&database),
            "--library-root",
            &format!("drill/films={}", text(&volume)),
            "--script",
            "0.5:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "2.5",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );
    assert_eq!(run.exit, "0", "{}", run.log);
    image::open(frames.join("002.50.png"))
        .unwrap_or_else(|error| panic!("{error}\n{}", run.log))
        .to_rgb8()
}
