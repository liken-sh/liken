// The screens the browser draws under a real compositor: the wall and
// its band, the strip over every screen, and a movie's page over the art
// a volume holds.

use iced_winit::core::Color;

use super::*;

#[test]
fn a_catalog_run_draws_the_poster_the_volume_holds() {
    let dir = workspace("catalog");
    let frames = dir.join("frames");
    let (database, volume) = fixture(&dir);

    // A run with no socket reads the file alone.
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
            "2.0",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    drawn(&frames.join("002.00.png"), &run);
}

#[test]
fn a_descent_draws_the_wall() {
    let dir = workspace("wall");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:enter,0.8:right,1.1:down",
            "--capture",
            &text(&frames),
            "--capture-at",
            "1.6",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);

    let frame = frames.join("001.60.png");
    assert_eq!(
        image::image_dimensions(&frame).ok(),
        Some((1920, 1080)),
        "{}\n{}",
        frame.display(),
        run.log
    );
    drawn(&frame, &run);
}

// Up from the first row of posters moves nothing on the wall, so focus
// reaches the strip, and the frame draws the mark around the search
// icon.
#[test]
fn the_strip_takes_focus_on_a_wall() {
    let dir = workspace("strip");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:enter,0.9:up",
            "--capture",
            &text(&frames),
            "--capture-at",
            "1.4",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    drawn(&frames.join("001.40.png"), &run);
}

// The search wall draws the field a person types in, which is the
// strip's layer, and, while it is shown, the grid a remote with no
// keyboard picks from. The grid is between the band and the results, so
// both frames draw the layer the wall stacks over its band.
#[test]
fn the_search_wall_draws_its_field_and_its_grid() {
    let dir = workspace("search");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:search,0.9:right,1.1:enter,1.6:s,1.9:e",
            "--capture",
            &text(&frames),
            "--capture-at",
            "1.4,2.2",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    // The first frame carries the grid, and the second carries the
    // results the typing narrowed to, with the grid gone.
    drawn(&frames.join("001.40.png"), &run);
    drawn(&frames.join("002.20.png"), &run);
}

// Up from the first row of a search wall puts focus on the strip, and
// the mark then goes around the field the icon expanded into.
#[test]
fn the_field_takes_focus_on_a_search_wall() {
    let dir = workspace("field");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:s,0.9:e,1.3:up",
            "--capture",
            &text(&frames),
            "--capture-at",
            "1.6",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    drawn(&frames.join("001.60.png"), &run);
}

// The strip is the browser's layer over whatever screen is on the
// stack, so every screen carries the reading. It is at the right of the home
// page and of a wall, and at the left of a title's page, whose picture is at
// the right. The box holds the reading alone. The presses are far apart, so a
// busy machine still draws each screen before the press that leaves it.
#[test]
fn the_clock_draws_at_the_top_of_every_screen() {
    let dir = workspace("clock");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "4.0:down,4.5:right,5.0:enter,10.0:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "2.5,8.0,13.0",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    for (at, screen) in [
        ("002.50.png", "the home page"),
        ("008.00.png", "a wall"),
        ("013.00.png", "a title's page"),
    ] {
        let frame = frames.join(at);
        drawn(&frame, &run);
        lights_up(&frame, &run, screen);
    }
}

// The box the clock's reading draws in at 1920 by 1080. The reading
// ends on the side margin all three programs keep, 96 columns in from
// the right edge, and centers on the line the player's display places
// its own reading on. Nothing else draws inside the box: the search icon
// ends one strip gap to its left.
const CLOCK: (u32, u32, u32, u32) = (1694, 88, 1826, 126);

// The reading draws in the bright ink, so the box carries a reading only
// where it holds both a bright pixel and a dark one.
fn lights_up(frame: &Path, run: &Run, screen: &str) {
    let pixels = image::open(frame)
        .unwrap_or_else(|error| panic!("{}: {error}\n{}", frame.display(), run.log))
        .to_rgb8();

    let (left, top, right, bottom) = CLOCK;
    let channels = || {
        (left..right)
            .flat_map(|x| (top..bottom).map(move |y| (x, y)))
            .flat_map(|(x, y)| pixels.get_pixel(x, y).0)
    };
    let brightest = channels().max().expect("the box holds pixels");
    assert!(
        brightest > 64,
        "{screen}: {} reaches {brightest} of 255 inside {CLOCK:?}\n{}",
        frame.display(),
        run.log
    );

    let darkest = channels().min().expect("the box holds pixels");
    assert!(
        darkest < 64,
        "{screen}: {} falls to {darkest} of 255 inside {CLOCK:?}\n{}",
        frame.display(),
        run.log
    );
}

// The last screen a select opened. A press that lands one row off still draws
// a frame, so a test that means one screen asks for it by name.
fn reached(run: &Run, screen: &str) {
    let opened = run
        .log
        .lines()
        .rfind(|line| line.contains("press enter: "))
        .unwrap_or_default();
    assert!(
        opened.contains(&format!("opened {screen}")),
        "{opened}\n{}",
        run.log
    );
}

// A select on a movie opens its page, which draws the backdrop, the
// text, the buttons, and the set strip on one frame.
#[test]
fn a_select_on_a_movie_draws_its_page() {
    let dir = workspace("page");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:enter,1.4:down",
            "--capture",
            &text(&frames),
            "--capture-at",
            "1.8",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    reached(&run, "the movie page");
    drawn(&frames.join("001.80.png"), &run);
}

// A page over a catalog draws the art the volume holds: the backdrop at the
// right, a page of the backdrop's own color at the left, and the logo where
// the title would otherwise be.
#[test]
fn a_catalog_page_draws_the_backdrop_and_the_logo() {
    let dir = workspace("catalog-page");
    let frames = dir.join("frames");
    let (database, volume) = fixture(&dir);

    let run = headless(
        &dir,
        &[
            "--catalog",
            &text(&database),
            "--library-root",
            &format!("drill/films={}", text(&volume)),
            "--script",
            "0.5:enter,1.5:enter",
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
    drawn(&frames.join("002.50.png"), &run);
}

// A light backdrop makes a light page, and the clock and the title draw dark
// on it. The page keeps its color under the rows, where no art is.
#[test]
fn a_light_backdrop_makes_a_light_page() {
    let dir = workspace("light-page");
    let frames = dir.join("frames");
    let (database, volume) = fixture(&dir);
    image::RgbImage::from_pixel(640, 360, image::Rgb([236, 230, 214]))
        .save(volume.join("backdrop.jpg"))
        .expect("write the light backdrop");

    let run = headless(
        &dir,
        &[
            "--catalog",
            &text(&database),
            "--library-root",
            &format!("drill/films={}", text(&volume)),
            "--script",
            "1.0:enter,3.0:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "9.0",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    let path = frames.join("009.00.png");
    drawn(&path, &run);
    lights_up(&path, &run, "a light page");
    let pixels = image::open(&path)
        .unwrap_or_else(|error| panic!("{}: {error}\n{}", path.display(), run.log))
        .to_rgb8();
    for at in [(20, 20), (20, 1060), (1900, 20), (1900, 1060)] {
        let shown = pixels.get_pixel(at.0, at.1).0;
        assert!(shown.iter().all(|part| *part > 190), "{shown:?} at {at:?}");
    }
}

// A select on an episode opens its series' page, and down puts focus on the
// episode's still, in the second season. The header stands still at the top of
// the frame and the wall of stills scrolls in the region under it.
#[test]
fn a_series_page_scrolls_into_its_second_season() {
    let dir = workspace("series");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:down,0.9:enter,1.7:down",
            "--capture",
            &text(&frames),
            "--capture-at",
            "2.7",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    reached(&run, "the series page");
    drawn(&frames.join("002.70.png"), &run);
}

// A select on an episode opens its series' page with focus on the playback row
// in the header, and right puts it on the first mark beside the buttons.
#[test]
fn an_episodes_row_draws_its_status_line() {
    let dir = workspace("episode-line");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:down,0.9:enter,1.7:right",
            "--capture",
            &text(&frames),
            "--capture-at",
            "2.1",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    reached(&run, "the series page");
    drawn(&frames.join("002.10.png"), &run);
}

// A select on a headshot opens the person's page, which draws the
// headshot, the words beside it, and the wall of their works.
#[test]
fn a_select_on_a_headshot_draws_the_persons_page() {
    let dir = workspace("person");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.5:enter,1.4:down,2.2:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "2.6",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    reached(&run, "the person page");
    drawn(&frames.join("002.60.png"), &run);
}

// A person of one of the sample's invented careers, found by a word of
// their name, with two people at the screen so the axis draws every seen
// state. `keys` are the presses after the page opens, from 2.6 seconds on.
fn career(name: &str, word: &str, keys: &str) {
    let dir = workspace(name);
    let frames = dir.join("frames");
    let typed: Vec<String> = word
        .chars()
        .enumerate()
        .map(|(at, letter)| format!("{:.1}:{letter}", 0.5 + at as f64 / 10.0))
        .collect();
    let script = format!(
        "{},1.4:down,1.5:down,1.6:down,1.7:down,1.8:down,2.2:enter{keys}",
        typed.join(",")
    );

    let run = headless(
        &dir,
        &[
            "--script",
            &script,
            "--audience",
            "Ada,Ben",
            "--capture",
            &text(&frames),
            "--capture-at",
            "4.0",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    drawn(&frames.join("004.00.png"), &run);
}

// A long career draws the axis in dots, from the birth, with a running
// series, and the label over the year that holds focus.
#[test]
fn a_long_career_draws_its_axis_with_a_year_in_focus() {
    career("long-career", "long", ",2.6:left,2.8:up,3.0:left,3.2:left");
}

// A busy career draws the axis in bars.
#[test]
fn a_busy_career_draws_its_axis_in_bars() {
    career("busy-career", "busy", ",2.6:up,2.8:left");
}

// A short life draws the line faded in, the death's mark inside the span,
// and the dimmer line after it.
#[test]
fn a_short_life_draws_its_death_on_the_axis() {
    career("short-life", "life", ",2.6:left");
}

// A playwright filmed long after the death draws the death at the faded
// end of the line.
#[test]
fn a_late_playwright_draws_the_death_before_the_axis() {
    career("playwright", "playwr", ",2.6:left");
}

// A select on Play enters the loading state. Nothing answers the
// request here, so the state holds: the frame draws the page's ground alone,
// the logo at the centre of it, and the mark under the logo.
#[test]
fn a_play_press_draws_the_loading_state() {
    let dir = workspace("loading");
    let frames = dir.join("frames");
    let (database, volume) = fixture(&dir);
    playable(&database);

    let run = headless(
        &dir,
        &[
            "--catalog",
            &text(&database),
            "--library-root",
            &format!("drill/films={}", text(&volume)),
            "--script",
            "0.5:enter,1.5:enter,2.5:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "3.5",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    drawn(&frames.join("003.50.png"), &run);
}

// The lights answer the `Player`'s status, so a `Play` that this browser
// never asked for dims the page it stands on. The dim is one fill over
// the page and its strip.
//
// The renderer composites in linear light, so `look::LIGHTS_FLOOR` at an
// eighth of full reads as about a third of the value it dimmed: the page
// reaches 89 of 255 with the lights down where it reaches 232 at full.
// The check is a half of the reading and not an eighth for that reason.
#[test]
fn a_status_off_idle_dims_the_page_under_it() {
    let full = page_brightness("full", None);
    let down = page_brightness("dimmed", Some("{\"activity\":\"Starting\"}"));

    assert!(
        u32::from(down) * 2 < u32::from(full),
        "the page reaches {down} of 255 with the lights down and {full} at full"
    );
}

// The topic the operator names for the `Player`'s retained status.
pub(super) const STATUS_TOPIC: &str = "liken/media/players/house/den/status";

// The band of rows under the strip, which the page draws in whole, so a
// reading is of the page and never of the clock.
const PAGE: (u32, u32) = (media_browser::views::band::HEIGHT as u32 + 2, 1080);

// The brightest channel a movie page reaches in one run, with the status
// this broker states while the page draws. The run browses the fixture
// catalog, whose one library holds one movie, so the two presses land on
// that movie's page and nothing presses Play.
fn page_brightness(name: &str, status: Option<&str>) -> u8 {
    let dir = workspace(name);
    let frames = dir.join("frames");
    let (database, volume) = fixture(&dir);
    let broker = status.map(|payload| broker::publishing(STATUS_TOPIC, payload));
    let environment = match &broker {
        None => Vec::new(),
        Some(broker) => vec![
            ("MEDIA_BUS_ADDRESS", broker.address.as_str()),
            ("MEDIA_PLAYER_NAME", "den"),
            ("MEDIA_PLAYER_STATUS_TOPIC", STATUS_TOPIC),
        ],
    };

    let run = headless_with(
        &dir,
        &environment,
        &[
            "--catalog",
            &text(&database),
            "--library-root",
            &format!("drill/films={}", text(&volume)),
            "--script",
            "0.5:enter,1.5:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "4.0",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    let path = frames.join("004.00.png");
    drawn(&path, &run);
    let pixels = image::open(&path)
        .unwrap_or_else(|error| panic!("{}: {error}\n{}", path.display(), run.log))
        .to_rgb8();
    let (top, bottom) = PAGE;
    (top..bottom)
        .flat_map(|y| (0..pixels.width()).map(move |x| (x, y)))
        .flat_map(|(x, y)| pixels.get_pixel(x, y).0)
        .max()
        .expect("the band holds pixels")
}

// A live level on the bus brings up the volume row, which draws
// over whatever screen the browser holds.
#[test]
fn a_level_on_the_bus_draws_the_volume_row() {
    let frame = a_level_of("volume", "{\"level\":0.4,\"muted\":false}");

    paints(&frame, bar(), media_browser::look::Ink::black().accent);
}

// The muted flag draws on the glyph alone, so the bar still fills to the
// level and the speaker draws in the muted ink.
#[test]
fn a_muted_level_draws_the_slash_on_the_glyph() {
    let frame = a_level_of("muted", "{\"level\":0.4,\"muted\":true}");

    paints(&frame, bar(), media_browser::look::Ink::black().accent);
    paints(
        &frame,
        glyph(),
        media_browser::look::Ink::black().muted.color,
    );
}

// The topic the operator names for a unit whose level it relays.
const VOLUME_TOPIC: &str = "liken/media/players/house/den/volume";

// Two points of the row in a 1920 by 1080 frame, which the frames below
// are read at. The row is in the top right corner: the number's box ends
// on the screen's side margin, the bar is the 220 before the 84 the
// number reserves, and a level of 0.4 fills the first 88 of it.
// The glyph is 26 wide and 16 to the left of the bar, and its point is
// inside the speaker's driver box, clear of the outline of the slash. Both
// parts stand on the middle of the number's line, 56 from the top.
fn on_the_row(x: u32, under: f32) -> (u32, u32) {
    let line = media_browser::views::text::height(1, media_browser::look::ROW_NAME);
    (x, (56.0 + line / 2.0 + under) as u32)
}

fn bar() -> (u32, u32) {
    on_the_row(1564, 1.0)
}

fn glyph() -> (u32, u32) {
    on_the_row(1491, 2.0)
}

// The broker sends one press on subscription. Capture the middle of
// the four-second hold so the row has faded in and has yet to fade out.
fn a_level_of(name: &str, payload: &str) -> Frame {
    let dir = workspace(name);
    let frames = dir.join("frames");
    let broker = broker::publishing(VOLUME_TOPIC, payload);

    let run = headless_with(
        &dir,
        &[
            ("MEDIA_BUS_ADDRESS", &broker.address),
            ("MEDIA_PLAYER_NAME", "den"),
            ("MEDIA_PLAYER_VOLUME_TOPIC", VOLUME_TOPIC),
        ],
        &[
            "--script",
            "0.5:enter",
            "--capture",
            &text(&frames),
            "--capture-at",
            "2.0",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    let path = frames.join("002.00.png");
    drawn(&path, &run);
    Frame {
        path,
        run,
        _dir: dir,
    }
}

// A captured frame, and the run that wrote it, so a failed reading reports
// the log of the run it came from.
// The run's directory is held here because it removes itself when it
// drops, and the frame is read after `a_level_of` answers.
struct Frame {
    path: PathBuf,
    run: Run,
    _dir: Workspace,
}

// The row draws its parts at full opacity over the frame under it, so a
// point inside one of them carries that part's own colour, and the frame
// proves the row by holding it.
fn paints(frame: &Frame, at: (u32, u32), color: Color) {
    let pixels = image::open(&frame.path)
        .unwrap_or_else(|error| panic!("{}: {error}\n{}", frame.path.display(), frame.run.log))
        .to_rgb8();

    let (x, y) = at;
    let drawn = *pixels.get_pixel(x, y);
    let apart = |part: f32, drawn: u8| (part * 255.0 - f32::from(drawn)).abs();
    assert!(
        apart(color.r, drawn.0[0]) <= 1.0
            && apart(color.g, drawn.0[1]) <= 1.0
            && apart(color.b, drawn.0[2]) <= 1.0,
        "{} draws {drawn:?} at {x},{y}, and the row draws {color:?} there\n{}",
        frame.path.display(),
        frame.run.log
    );
}

// The film the fixture movie plays, so a select on Play resolves a list
// and the page enters the loading state. The other runs need no film,
// because they never press Play.
fn playable(database: &Path) {
    let connection = rusqlite::Connection::open(database).expect("open the fixture database");
    connection
        .execute(
            "INSERT INTO files (library, path, type, role, duration_ms) \
             VALUES ('drill/films', 'Vespera Coppice (1994).mkv', 'video', 'primary', 5400000)",
            (),
        )
        .expect("insert the fixture film");
    connection
        .execute(
            "INSERT INTO file_items (library, path, item) \
             VALUES ('drill/films', 'Vespera Coppice (1994).mkv', 'movie:path:one')",
            (),
        )
        .expect("link the fixture film");
}

// The franchise page: nine presses down rest on the last row of the
// home page, whatever the day drew and whatever it left empty, and two
// presses up from there reach the libraries strip. A select opens the
// features wall, a select on its first film opens the page, and four presses
// down, past the cast, the crew, and the set, reach the franchise strip's
// heading. A select there opens the franchise's own page, where
// the rows draw across the universes with the era rail beside them.
#[test]
fn a_select_on_a_franchise_strip_draws_the_franchise_page() {
    let dir = workspace("franchise");
    let frames = dir.join("frames");

    let run = headless(
        &dir,
        &[
            "--script",
            "0.4:down,0.55:down,0.7:down,0.85:down,1.0:down,1.15:down,1.3:down,1.45:down,\
             1.6:down,1.9:up,2.2:up,2.5:enter,\
             3.0:enter,3.3:down,3.5:down,3.7:down,3.9:down,4.6:enter,5.6:down,5.9:down,6.2:down,6.5:down,\
             7.2:left,8.0:down,8.6:right,9.4:down,9.7:down,10.0:down,10.3:down,10.6:down",
            "--capture",
            &text(&frames),
            "--capture-at",
            "4.2,5.2,7.0,7.8,9.0,11.2",
            "--size",
            "1920x1080",
            "--quit-after",
            "25",
        ],
    );

    assert_eq!(run.exit, "0", "{}", run.log);
    reached(&run, "the franchise page");
    for at in [
        "004.20.png",
        "005.20.png",
        "007.00.png",
        "007.80.png",
        "009.00.png",
        "011.20.png",
    ] {
        drawn(&frames.join(at), &run);
    }
}
