//! Runs a [`Screen`] in a Wayland window.
//!
//! It is the harness of `media-operator`'s idle screen without the parts
//! that this program has no use for: keys, scripts, and statistics. It runs
//! a winit event loop of its own and not `iced::application`, because frame
//! capture needs the renderer, and because a window that is gone has to end
//! the process so that [`respawn`] can start it again.

#[cfg(feature = "capture")]
pub mod capture;
#[cfg(feature = "capture")]
pub mod fault;
pub mod frame;
pub mod graphics;
pub mod guard;
pub mod options;
pub mod respawn;
pub mod watchdog;

use std::time::Instant;

use iced_wgpu::Renderer;
use iced_wgpu::graphics::Viewport;
use iced_winit::Clipboard;
use iced_winit::core::{Color, Element, Size, Theme};
use iced_winit::runtime::user_interface;
use iced_winit::winit;

use winit::event::WindowEvent;
use winit::event_loop::{ActiveEventLoop, ControlFlow, EventLoop};

#[cfg(feature = "capture")]
use capture::Captures;
use graphics::Graphics;
use guard::Marks;
pub use options::{Invocation, Options};
use watchdog::Watchdog;

/// Wakes the event loop, from any thread.
pub type Waker = Box<dyn Fn() + Send>;

/// A screen the harness can run. Each time is in seconds since the first
/// frame.
pub trait Screen {
    /// The clear color of each frame.
    fn background(&self) -> Color;

    /// Receives a waker for the screen's sources. After each wake the
    /// harness calls [`Screen::pump`].
    fn wake_by(&mut self, wake: Waker);

    /// Applies what the sources sent since the last call, and returns
    /// whether the view changed.
    fn pump(&mut self, at: f64) -> bool;

    /// Sets the size of the next [`Screen::view`], in logical pixels.
    fn resize(&mut self, size: Size);

    /// Sets the time of the next [`Screen::view`].
    fn tick(&mut self, at: f64);

    fn view(&self) -> Element<'_, (), Theme, Renderer>;

    /// The next second at which the view changes without a message, or
    /// `None` when only a message can change it.
    ///
    /// `at` is the second of the last frame and not the current time. So a
    /// motion that ended since then still gets the frame that shows its end.
    fn next_frame(&self, at: f64) -> Option<f64>;
}

/// Runs a screen until `--quit-after`, the last capture, or a request from
/// the compositor to close. Returns an error when the compositor goes away.
pub fn run<S: Screen + 'static>(mut screen: S, options: Options) -> Result<(), String> {
    // iced shapes the first text with a fallback font when the fonts aren't
    // loaded before it.
    liken_iced::font::load();
    let watchdog = Watchdog::new(options.window_grace, Instant::now());

    let event_loop = match EventLoop::new() {
        Ok(event_loop) => event_loop,
        Err(error) => {
            watchdog.expire(&format!("no connection to the compositor: {error}"));
            return Err(error.to_string());
        }
    };
    // The user event is empty, because `about_to_wait` runs after each one
    // and calls `Screen::pump`.
    let proxy = event_loop.create_proxy();
    screen.wake_by(Box::new(move || {
        let _ = proxy.send_event(());
    }));

    let marks = Marks::default();
    if let Some(grace) = options.window_grace {
        let proxy = event_loop.create_proxy();
        guard::start(grace, marks.clone(), move || {
            let _ = proxy.send_event(());
        });
    }

    let mut app = App {
        watchdog,
        marks,
        stopped: false,
        state: State::Loading(Some((screen, options))),
    };
    let outcome = event_loop.run_app(&mut app);
    if app.stopped {
        return outcome.map_err(|error| error.to_string());
    }

    // Nothing asked the loop to end, so the Wayland connection did. The
    // process can't connect again, and with a grace period it exits here
    // for the supervisor to start it again.
    let reason = match outcome {
        Ok(()) => "the compositor stopped answering".to_string(),
        Err(error) => format!("the compositor stopped answering: {error}"),
    };
    app.watchdog.expire(&reason);
    Err(reason)
}

/// The state of a run that has a window.
pub struct Ready<S: Screen> {
    screen: S,
    graphics: Graphics,
    viewport: Viewport,
    cache: user_interface::Cache,
    clipboard: Clipboard,
    resized: bool,
    /// When the first frame was drawn, which is second 0 of the screen's
    /// clock.
    start: Option<Instant>,
    last_frame_at: f64,
    /// When the loop last tried to draw a frame, whether it could or not.
    tried_at: f64,
    /// The last try failed.
    failing: bool,
    marks: Marks,
    /// The screen's sources changed the view since the last frame.
    changed: bool,
    quit_after: Option<f64>,
    #[cfg(feature = "capture")]
    captures: Option<Captures>,
    #[cfg(feature = "capture")]
    fault: Option<fault::Fault>,
    stopped: bool,
}

struct App<S: Screen> {
    watchdog: Watchdog,
    marks: Marks,
    /// The run ended because something asked for it, and not because the
    /// compositor went away.
    stopped: bool,
    state: State<S>,
}

enum State<S: Screen> {
    Loading(Option<(S, Options)>),
    Ready(Box<Ready<S>>),
    /// The run is over and the graphics are already dropped.
    Done,
}

impl<S: Screen> winit::application::ApplicationHandler for App<S> {
    fn resumed(&mut self, event_loop: &ActiveEventLoop) {
        let State::Loading(waiting) = &mut self.state else {
            return;
        };
        let Some((screen, options)) = waiting.take() else {
            return;
        };
        // Without a window the state stays `Loading`, and the watchdog keeps
        // counting its grace period.
        let Some(graphics) = graphics::open(event_loop, options.size) else {
            *waiting = Some((screen, options));
            return;
        };
        self.watchdog.present();
        self.state = State::Ready(Box::new(Ready::new(
            screen,
            graphics,
            options,
            self.marks.clone(),
        )));
    }

    fn window_event(
        &mut self,
        event_loop: &ActiveEventLoop,
        _id: winit::window::WindowId,
        event: WindowEvent,
    ) {
        let State::Ready(ready) = &mut self.state else {
            return;
        };
        match event {
            WindowEvent::RedrawRequested => ready.frame(event_loop),
            WindowEvent::Resized(_) | WindowEvent::ScaleFactorChanged { .. } => {
                ready.resized = true;
            }
            WindowEvent::CloseRequested => ready.stop(event_loop),
            // The run never opens a second window.
            WindowEvent::Destroyed => self.watchdog.missing(Instant::now()),
            _ => {}
        }
    }

    fn about_to_wait(&mut self, event_loop: &ActiveEventLoop) {
        // A compositor that never creates the window sends no event, so the
        // loop sleeps until the grace period ends.
        self.watchdog.expire_if_late(Instant::now());
        if let Some(deadline) = self.watchdog.deadline() {
            event_loop.set_control_flow(ControlFlow::WaitUntil(deadline));
            // Without a window there is no old picture, and the watchdog
            // ends the process.
            self.marks.mark();
            return;
        }
        if let State::Ready(ready) = &mut self.state {
            ready.pace(event_loop);
        }
    }

    fn exiting(&mut self, _event_loop: &ActiveEventLoop) {
        if let State::Ready(ready) = &self.state {
            self.stopped = ready.stopped;
        }
        // wgpu's GL backend has an EGL display on the compositor's Wayland
        // connection, and dropping it sends requests. winit closes the
        // connection after this function, so the graphics are dropped here.
        self.state = State::Done;
    }
}

impl<S: Screen> Ready<S> {
    fn new(mut screen: S, graphics: Graphics, options: Options, marks: Marks) -> Self {
        let viewport = Viewport::with_physical_size(
            Size::new(graphics.size.0, graphics.size.1),
            graphics.window.scale_factor() as f32,
        );
        screen.resize(viewport.logical_size());
        Self {
            screen,
            viewport,
            graphics,
            cache: user_interface::Cache::new(),
            clipboard: Clipboard::unconnected(),
            resized: false,
            start: None,
            last_frame_at: 0.0,
            tried_at: 0.0,
            failing: false,
            marks,
            changed: false,
            quit_after: options.quit_after,
            #[cfg(feature = "capture")]
            captures: Captures::requested(options.capture_dir, options.capture_at),
            #[cfg(feature = "capture")]
            fault: options.fault,
            stopped: false,
        }
    }
}
