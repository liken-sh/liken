//! A studio whose screen is drawn into a picture.

use std::path::Path;
use std::sync::{Mutex, MutexGuard, Once, PoisonError};

use iced_wgpu::Renderer;
use iced_widget::graphics::text::font_system;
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

/// The Vulkan loader isn't safe while one test opens a device and another one
/// opens or closes its own. It looks through a list of all of them without a
/// lock, and crashed in `vkGetDeviceProcAddr`. The program has one device.
static LOADER: Mutex<()> = Mutex::new(());

fn loader() -> MutexGuard<'static, ()> {
    LOADER.lock().unwrap_or_else(PoisonError::into_inner)
}

/// A renderer that is made and dropped while no other one is.
struct Graphics(Option<Renderer>);

impl Graphics {
    fn new() -> Self {
        let _alone = loader();
        let made = <Renderer as Headless>::new(Font::default(), Pixels(16.0), Some("wgpu"));
        Self(block_on(made))
    }

    fn renderer(&mut self) -> &mut Renderer {
        self.0.as_mut().expect("a Vulkan device, such as lavapipe")
    }
}

impl Drop for Graphics {
    fn drop(&mut self) {
        let _alone = loader();
        self.0 = None;
    }
}

/// Loads the fonts as the program does, with small ones for Japanese and Korean
/// in the place of the ones of the image.
fn load_fonts() {
    static FALLBACK: Once = Once::new();
    let fallback: [&'static [u8]; 2] = [
        include_bytes!("../../../../brand/iced/tests/fonts/NotoSansCJKjp-subset.otf"),
        include_bytes!("../../../../brand/iced/tests/fonts/NotoSansCJKkr-subset.otf"),
    ];
    FALLBACK.call_once(|| {
        let mut fonts = font_system().write().expect("locking the font system");
        for font in fallback {
            fonts.load_font(font.into());
        }
    });
    liken_iced::font::load();
}

pub struct Studio {
    client: Client,
    graphics: Graphics,
    surface: (u32, u32),
    now: f64,
}

impl Studio {
    pub fn new(surface: (u32, u32)) -> Self {
        load_fonts();
        let graphics = Graphics::new();
        let mut client = Client::new(String::new());
        client.resize(Size::new(surface.0 as f32, surface.1 as f32));
        Self {
            client,
            graphics,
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

    /// Hears something else than a line.
    pub fn hear(&mut self, heard: &Heard) {
        self.client.hear(heard, self.now);
    }

    /// How long the screen would sleep now, in seconds.
    pub fn next_frame(&self) -> Option<f64> {
        let next = self.client.next_frame(self.now)?;
        Some(((next - self.now) * 1000.).round() / 1000.)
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
        renderer::Renderer::reset(self.graphics.renderer(), Rectangle::with_size(size));
        let mut interface = UserInterface::build(
            self.client.view(),
            size,
            Cache::new(),
            self.graphics.renderer(),
        );
        interface.draw(
            self.graphics.renderer(),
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
            self.graphics.renderer(),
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
