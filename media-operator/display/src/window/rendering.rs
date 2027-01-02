// Render the same stack of transparent canvases as the playback window.
// A claim can give the window a smaller region than the video, so these
// tests run at half the design size.
use super::tests::{OFFER, block, display, message, present, property, settle, words};
use super::*;
use iced::advanced::renderer::Headless;
use iced::advanced::{Layout, Renderer as _, layout, renderer, widget};
use iced::mouse::Cursor;
use serde_json::json;
use std::sync::{Mutex, MutexGuard, PoisonError};

mod bands;
mod cards;
mod scenes;

const WIDTH: u32 = 960;
const HEIGHT: u32 = 540;
const OUTPUT: Size = Size::new(WIDTH as f32, HEIGHT as f32);

/// The Vulkan loader isn't safe while one test opens a device and another one
/// opens or closes its own. It looks through a list of all of them without a
/// lock, and it crashed the tests of recording-operator's screen. The display
/// has one device.
static LOADER: Mutex<()> = Mutex::new(());

fn loader() -> MutexGuard<'static, ()> {
    LOADER.lock().unwrap_or_else(PoisonError::into_inner)
}

/// A renderer that is made and dropped while no other one is.
struct Graphics(Option<Renderer>);

impl Graphics {
    fn new() -> Self {
        let _alone = loader();
        let made =
            <Renderer as Headless>::new(iced::Font::default(), iced::Pixels(16.0), Some("wgpu"));
        Self(block_on(made))
    }

    fn renderer(&mut self) -> &mut Renderer {
        self.0
            .as_mut()
            .expect("a headless wgpu adapter, such as lavapipe")
    }
}

/// Runs a future on this thread. Only the setup of wgpu is asynchronous.
fn block_on<F: Future>(future: F) -> F::Output {
    struct Unpark(std::thread::Thread);

    impl std::task::Wake for Unpark {
        fn wake(self: std::sync::Arc<Self>) {
            self.0.unpark();
        }
    }

    let waker = std::sync::Arc::new(Unpark(std::thread::current())).into();
    let mut context = std::task::Context::from_waker(&waker);
    let mut future = std::pin::pin!(future);
    loop {
        match future.as_mut().poll(&mut context) {
            std::task::Poll::Ready(output) => return output,
            std::task::Poll::Pending => std::thread::park(),
        }
    }
}

impl Drop for Graphics {
    fn drop(&mut self) {
        let _alone = loader();
        self.0 = None;
    }
}

struct Overlay {
    display: Display,
    graphics: Graphics,
    output: Size,
    /// The output pixels in one logical pixel.
    density: f32,
}

impl Overlay {
    fn new() -> Self {
        Self::on(OUTPUT)
    }

    fn on(output: Size) -> Self {
        let graphics = Graphics::new();
        let (mut display, _) = display();
        let _ = display.update(Message::Resized(output));
        Self {
            display,
            graphics,
            output,
            density: 1.0,
        }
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
        let pixels = self.output * self.density;
        let (width, height) = (pixels.width as u32, pixels.height as u32);
        let bounds = Rectangle::with_size(self.output);
        let renderer = self.graphics.renderer();
        renderer.reset(bounds);
        let mut view = self.display.view();
        let mut tree = widget::Tree::new(view.as_widget());
        let node = view.as_widget_mut().layout(
            &mut tree,
            renderer,
            &layout::Limits::new(self.output, self.output),
        );
        view.as_widget().draw(
            &tree,
            renderer,
            &Theme::Dark,
            &renderer::Style::default(),
            Layout::new(&node),
            Cursor::Unavailable,
            &bounds,
        );
        let pixels = Headless::screenshot(
            renderer,
            Size::new(width, height),
            self.density,
            Color::TRANSPARENT,
        );
        Frame(image::RgbaImage::from_raw(width, height, pixels).unwrap())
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

    // Look for bright ink anywhere in the line box since glyph edges vary
    // by adapter.
    fn has_text(&self, x: u32, y: u32, w: u32, h: u32) -> bool {
        self.crop(x, y, w, h)
            .pixels()
            .any(|p| p[0] > 160 && p[3] > 160)
    }
}

/// Each line of text stays one line at every output size. Under the end time
/// the right column is empty, where a wrapped clock would run on.
#[tokio::test]
async fn text_never_wraps_whatever_the_output() {
    let ends = theme::MARGIN_Y + theme::LINE_PITCH + theme::type_scale::SMALL;
    for (width, height) in [(960, 540), (1920, 1080), (3840, 2160)] {
        let mut overlay = Overlay::on(Size::new(width as f32, height as f32));
        overlay.press(&["summon"]);
        let frame = overlay.frame();
        let at = |x: u32, y: u32| (x * width / 1920, y * width / 1920);
        let ((x, clock), (_, under), (wide, tall)) =
            (at(1600, 90), at(1600, ends.ceil() as u32), at(300, 80));
        assert!(frame.has_text(x, clock, wide, tall), "no clock at {width}");
        assert!(!frame.has_text(x, under, wide, tall), "wrapped at {width}");
    }
}

#[tokio::test]
async fn the_receiver_can_draw_its_own_indicator_without_a_second_bar() {
    // The middle of the row, in rows of the half-size output.
    let row = (crate::volume::MID_Y / 2.0) as u32;
    let mut overlay = Overlay::new();
    overlay.send(words(&["volume-changed", "0.25", "no", "no"]));
    assert!(overlay.frame().clear());

    overlay.send(words(&["volume-changed", "0.25", "no", "yes"]));
    let quiet = overlay.frame();
    assert!(quiet.clear_below(150));
    // Probe the fill and the track on either side of the quarter mark.
    assert!(quiet.green(775, row) > quiet.green(835, row));

    overlay.send(words(&["volume-changed", "0.8", "no", "yes"]));
    let loud = overlay.frame();
    assert!(loud.green(835, row) > quiet.green(835, row));

    overlay.send(words(&["volume-changed", "0.8", "yes", "yes"]));
    let muted = overlay.frame();
    assert_eq!(loud.green(835, row), muted.green(835, row));
    let icon = |frame: &Frame| frame.crop(736, row - 13, 21, 25);
    assert_ne!(icon(&loud), icon(&muted));
    overlay.send(Message::HideRow(overlay.display.row.armed.unwrap()));
    assert!(overlay.frame().clear());
}

#[tokio::test]
async fn the_audio_panel_closes_without_leaving_its_card_over_the_film() {
    let mut overlay = Overlay::new();
    overlay.send(present(r#"{"title":"The Harbor Bell","year":1926}"#));
    overlay.press(&["summon", "down", "down"]);
    let controls = overlay.frame();
    assert!(controls.has_text(0, 0, 480, 125));
    assert!(controls.has_text(0, 440, 960, 100));

    overlay.press(&["select"]);
    let panel = overlay.frame();
    assert!(panel.has_text(0, 150, 960, 280));
    overlay.send(property("audio-delay", json!(0.3)));
    let delayed = overlay.frame();
    assert!(
        panel.crop(0, 150, 960, 280) != delayed.crop(0, 150, 960, 280),
        "the delay marker did not move"
    );

    overlay.press(&["back"]);
    assert!(!overlay.frame().has_text(0, 150, 960, 280));
    overlay.press(&["back"]);
    assert!(overlay.frame().clear());
}

#[tokio::test]
async fn the_cast_follows_the_scene_and_clears_after_the_last_appearance() {
    let mut overlay = Overlay::new();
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
    assert!(overlay.frame().has_text(80, 341, 122, 45));
    overlay.press(&["up", "right"]);
    assert!(overlay.frame().has_text(254, 341, 120, 45));
    overlay.send(property("time-pos", json!(1250)));
    assert!(!overlay.frame().has_text(80, 341, 122, 45));
}

#[tokio::test]
async fn the_next_offer_moves_from_the_corner_to_a_column_after_landing() {
    use crate::arranger::{Event, VIDEO};
    let mut overlay = Overlay::new();
    overlay.send(block("next", OFFER));
    overlay.send(property("time-pos", json!(5940.0)));
    let card = overlay.frame();
    assert!(card.has_text(500, 250, 460, 290));
    assert!(!card.has_text(0, 0, 460, 540));
    // The film would step back with the grant while this card is up.
    overlay.send(block("next", "{}"));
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
