// Render the same stack of transparent canvases as the playback window.
// A claim can give the window a smaller region than the video, so these
// tests run at half the design size.
use super::tests::{OFFER, block, display, message, present, property, settle, words};
use super::*;
use iced::advanced::renderer::Headless;
use iced::advanced::{Layout, Renderer as _, layout, renderer, widget};
use iced::mouse::Cursor;
use serde_json::json;

const WIDTH: u32 = 960;
const HEIGHT: u32 = 540;
const OUTPUT: Size = Size::new(WIDTH as f32, HEIGHT as f32);

struct Overlay {
    display: Display,
    renderer: Renderer,
}

impl Overlay {
    async fn new() -> Self {
        let renderer =
            <Renderer as Headless>::new(iced::Font::default(), iced::Pixels(16.0), Some("wgpu"))
                .await
                .expect("a headless wgpu adapter, such as lavapipe");
        let (mut display, _) = display();
        let _ = display.update(Message::Resized(OUTPUT));
        Self { display, renderer }
    }

    fn send(&mut self, msg: Message) {
        let _ = self.display.update(msg);
        settle(&mut self.display);
    }

    fn press(&mut self, keys: &[&str]) {
        for key in keys {
            self.send(message(key));
        }
    }

    fn frame(&mut self) -> Frame {
        let bounds = Rectangle::with_size(OUTPUT);
        self.renderer.reset(bounds);
        let mut view = self.display.view();
        let mut tree = widget::Tree::new(view.as_widget());
        let node = view.as_widget_mut().layout(
            &mut tree,
            &self.renderer,
            &layout::Limits::new(OUTPUT, OUTPUT),
        );
        view.as_widget().draw(
            &tree,
            &mut self.renderer,
            &Theme::Dark,
            &renderer::Style::default(),
            Layout::new(&node),
            Cursor::Unavailable,
            &bounds,
        );
        let pixels = Headless::screenshot(
            &mut self.renderer,
            Size::new(WIDTH, HEIGHT),
            1.0,
            Color::TRANSPARENT,
        );
        Frame(image::RgbaImage::from_raw(WIDTH, HEIGHT, pixels).unwrap())
    }
}

struct Frame(image::RgbaImage);

impl Frame {
    fn clear(&self) -> bool {
        self.clear_below(0)
    }

    fn clear_below(&self, y: u32) -> bool {
        self.0.rows().skip(y as usize).flatten().all(|p| p[3] == 0)
    }

    fn crop(&self, x: u32, y: u32, w: u32, h: u32) -> image::RgbaImage {
        image::imageops::crop_imm(&self.0, x, y, w, h).to_image()
    }

    fn green(&self, x: u32, y: u32) -> u8 {
        self.0.get_pixel(x, y)[1]
    }

    // The scrims darken the video under the text. Look for bright ink
    // anywhere in the line box since glyph edges vary by adapter.
    fn has_text(&self, x: u32, y: u32, w: u32, h: u32) -> bool {
        self.crop(x, y, w, h)
            .pixels()
            .any(|p| p[0] > 160 && p[3] > 160)
    }
}

#[tokio::test]
async fn the_receiver_can_draw_its_own_indicator_without_a_second_bar() {
    let mut overlay = Overlay::new().await;
    overlay.send(words(&["volume-changed", "0.25", "no", "no"]));
    assert!(overlay.frame().clear());

    overlay.send(words(&["volume-changed", "0.25", "no", "yes"]));
    let quiet = overlay.frame();
    assert!(quiet.clear_below(150));
    // Probe the fill and the track on either side of the quarter mark.
    assert!(quiet.green(775, 99) > quiet.green(835, 99));

    overlay.send(words(&["volume-changed", "0.8", "no", "yes"]));
    let loud = overlay.frame();
    assert!(loud.green(835, 99) > quiet.green(835, 99));

    overlay.send(words(&["volume-changed", "0.8", "yes", "yes"]));
    let muted = overlay.frame();
    assert_eq!(loud.green(835, 99), muted.green(835, 99));
    assert_ne!(loud.crop(736, 86, 21, 25), muted.crop(736, 86, 21, 25));
    overlay.send(Message::HideRow(overlay.display.row.armed.unwrap()));
    assert!(overlay.frame().clear());
}

#[tokio::test]
async fn the_audio_panel_closes_without_leaving_its_shade_over_the_film() {
    let mut overlay = Overlay::new().await;
    overlay.send(present(r#"{"title":"The Harbor Bell","year":1926}"#));
    overlay.press(&["summon", "down", "down"]);
    let controls = overlay.frame();
    assert!(controls.has_text(0, 0, 480, 125));
    assert!(controls.has_text(0, 440, 960, 100));

    overlay.press(&["select"]);
    let panel = overlay.frame();
    assert!(panel.has_text(0, 150, 960, 295));
    overlay.send(property("audio-delay", json!(0.3)));
    let delayed = overlay.frame();
    assert!(
        panel.crop(0, 150, 960, 295) != delayed.crop(0, 150, 960, 295),
        "the delay marker did not move"
    );

    overlay.press(&["back"]);
    assert!(!overlay.frame().has_text(0, 150, 960, 295));
    overlay.press(&["back"]);
    assert!(overlay.frame().clear());
}

#[tokio::test]
async fn the_cast_follows_the_scene_and_clears_after_the_last_appearance() {
    let mut overlay = Overlay::new().await;
    overlay.send(present(
        r#"{"title":"The Harbor Bell","appearances":"spans.json","contributors":"people"}"#,
    ));
    let spans = Spans::parse(
        r#"{
        "format":"liken.sh/appearances/spans/v1",
        "released":"1926-12-31",
        "people":{
            "b":{"name":"Jules Hart","character":"The Keeper","born":"1895-10-04"},
            "m":{"name":"Lee Reed","character":"The Captain"}
        },
        "spans":[{"start":1190,"end":1210,"people":["b","m"]}]
    }"#,
    );
    overlay.send(Message::Cast(1, spans));
    overlay.press(&["summon"]);
    assert!(overlay.frame().has_text(84, 356, 122, 45));
    overlay.press(&["up", "right"]);
    assert!(overlay.frame().has_text(260, 356, 120, 45));
    overlay.send(property("time-pos", json!(1250)));
    assert!(!overlay.frame().has_text(84, 356, 122, 45));
}

#[tokio::test]
async fn the_next_offer_moves_from_the_corner_to_a_column_after_landing() {
    use crate::arranger::{Event, VIDEO};
    let mut overlay = Overlay::new().await;
    overlay.send(block("next", OFFER));
    overlay.send(property("time-pos", json!(5940.0)));
    let card = overlay.frame();
    assert!(card.has_text(500, 250, 460, 290));
    assert!(!card.has_text(0, 0, 460, 540));
    overlay.send(property("time-pos", json!(1200.0)));
    for event in [
        Event::Granted,
        Event::Region {
            width: WIDTH as i32,
            height: HEIGHT as i32,
        },
        Event::Surfaces {
            app_id: VIDEO.to_string(),
            count: 1,
        },
    ] {
        overlay.send(Message::Arranger(event));
    }
    overlay.send(block("next", OFFER));
    overlay.send(property("time-pos", json!(5940.0)));
    assert!(overlay.frame().clear());
    overlay.send(Message::Arranger(Event::Landed(1)));
    let column = overlay.frame();
    assert!(column.has_text(500, 0, 460, 540));
    assert!(!column.has_text(0, 0, 460, 540));
}
