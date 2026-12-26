//! A studio whose screen is drawn into a picture.

use std::path::Path;

use iced_wgpu::Renderer;
use iced_winit::core::renderer::{self, Headless};
use iced_winit::core::{Font, Pixels, Rectangle, Size, Theme, mouse};
use iced_winit::runtime::user_interface::{Cache, UserInterface};

use studio_screen::client::Client;
use studio_screen::harness::Screen;
use studio_screen::stream::Heard;

/// The panel of a laptop.
pub const LAPTOP: (u32, u32) = (1920, 1080);

/// A long, low touchscreen, such as one in a rack.
pub const RACK: (u32, u32) = (1280, 400);

pub struct Studio {
    client: Client,
    renderer: Renderer,
    surface: (u32, u32),
    now: f64,
}

impl Studio {
    pub fn new(surface: (u32, u32)) -> Self {
        liken_iced::font::load();
        let renderer = block_on(<Renderer as Headless>::new(
            Font::default(),
            Pixels(16.0),
            Some("wgpu"),
        ))
        .expect("a Vulkan device, such as lavapipe");
        let mut client = Client::new(String::new());
        client.resize(Size::new(surface.0 as f32, surface.1 as f32));
        Self {
            client,
            renderer,
            surface,
            now: 0.0,
        }
    }

    /// Hears `line` now, and again every second for `seconds` seconds, as
    /// `control` repeats it.
    pub fn hear_until(&mut self, line: &str, seconds: u32) {
        self.client.hear(&Heard::Line(line.into()), self.now);
        for second in 1..=seconds {
            self.wait(1);
            let line = later(line, second);
            self.client.hear(&Heard::Line(line), self.now);
        }
    }

    /// Lets time pass without a line.
    pub fn wait(&mut self, seconds: u32) {
        self.now += f64::from(seconds);
    }

    /// The lines carry control's monotonic time in milliseconds. Give
    /// the first line of a session its history before playing on.
    pub fn replay(&mut self, lines: &str, mut overview: Option<&str>) {
        let mut lines = lines.lines().peekable();
        while let Some(line) = lines.next() {
            let fields: serde_json::Value = serde_json::from_str(line).unwrap();
            self.now = fields["now"].as_f64().unwrap() / 1000.0;
            self.client.hear(&Heard::Line(line.to_owned()), self.now);
            if fields["session"].is_object()
                && let Some(text) = overview.take()
            {
                self.client.overview(text);
            }
            if lines.peek().is_some() {
                self.client.tick(self.now);
            }
        }
    }

    /// Build the same geometry for the benchmark and for the pictures.
    pub fn frame(&mut self) {
        let (width, height) = self.surface;
        let size = Size::new(width as f32, height as f32);
        self.client.tick(self.now);
        renderer::Renderer::reset(&mut self.renderer, Rectangle::with_size(size));
        let mut interface =
            UserInterface::build(self.client.view(), size, Cache::new(), &mut self.renderer);
        interface.draw(
            &mut self.renderer,
            &Theme::Dark,
            &renderer::Style::default(),
            mouse::Cursor::Unavailable,
        );
    }

    /// Draws the screen as it is now.
    pub fn draw(&mut self, name: &str) -> image::RgbImage {
        self.frame();
        let (width, height) = self.surface;
        let pixels = Headless::screenshot(
            &mut self.renderer,
            Size::new(width, height),
            1.0,
            self.client.background(),
        );
        let picture = image::RgbaImage::from_raw(width, height, pixels).expect("a full picture");
        if let Ok(directory) = std::env::var("STUDIO_SCREEN_PICTURES") {
            let path = Path::new(&directory).join(format!("{name}.png"));
            picture.save(path).expect("saving the picture");
        }
        image::DynamicImage::from(picture).to_rgb8()
    }
}

/// The same line this many seconds later. An older `control` sends no clock.
fn later(line: &str, seconds: u32) -> String {
    let Ok(mut fields) = serde_json::from_str::<serde_json::Value>(line) else {
        return line.into();
    };
    let Some(now) = fields["now"].as_f64() else {
        return line.into();
    };
    fields["now"] = serde_json::json!(now + 1000.0 * f64::from(seconds));
    fields.to_string()
}

fn testdata() -> std::path::PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("testdata")
}

/// The names of the examples in `testdata/`.
pub fn examples() -> Vec<String> {
    let mut names: Vec<String> = std::fs::read_dir(testdata())
        .expect("reading testdata")
        .map(|entry| entry.expect("reading an entry").path())
        .filter(|path| {
            path.extension()
                .is_some_and(|extension| extension == "json")
        })
        .map(|path| path.file_stem().unwrap().to_string_lossy().into_owned())
        .collect();
    names.sort();
    names
}

pub fn example(name: &str) -> String {
    let path = testdata().join(format!("{name}.json"));
    std::fs::read_to_string(&path)
        .unwrap_or_else(|error| panic!("reading {}: {error}", path.display()))
}

/// The names of a studio with many microphones.
const NAMES: [&str; 18] = [
    "kick",
    "kick-out",
    "snare-top",
    "snare-bottom",
    "hi-hat",
    "tom-1",
    "tom-2",
    "floor-tom",
    "overhead-left",
    "overhead-right",
    "room-left",
    "room-right",
    "bass",
    "guitar-left",
    "guitar-right",
    "keys",
    "backing-vocal",
    "vocal",
];

/// A line with this many tracks, each at the peak that `peak` gives it.
pub fn tracks(state: &str, count: usize, peak: impl Fn(usize) -> f64) -> String {
    let tracks: Vec<String> = (0..count)
        .map(|track| {
            let name = NAMES
                .get(track)
                .map_or(format!("line-{}", track + 1), |name| name.to_string());
            format!(r#"{{"name":"{name}","peak":{:?}}}"#, peak(track))
        })
        .collect();
    format!(
        r#"{{"state":"{state}","studio":"practice-room",
            "session":{{"name":"practice-1","seconds":2527.0,"gaps":0}},
            "tracks":[{}]}}"#,
        tracks.join(",")
    )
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
