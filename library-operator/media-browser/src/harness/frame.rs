// One pass of the frame loop: the script's keys, the draw, the capture, and
// the numbers. The pass ends by setting the pace of the next one.

use iced_wgpu::graphics::Viewport;
use iced_wgpu::wgpu;
use iced_winit::core::time::Instant;
use iced_winit::core::{Color, Event, Size, Theme, mouse, renderer, window};
use iced_winit::runtime::user_interface::UserInterface;
use iced_winit::winit::event_loop::{ActiveEventLoop, ControlFlow};

use super::capture::{self, Captures};
use super::graphics::configure;
use super::stats::millis;
use super::timeline::{self, Wake};
use super::{QUIT, Ready, Screen};
use liken_iced::screen::CANVAS_HEIGHT;

/// The least time between two frames, one sixtieth of a second. The surface
/// presents without vsync, so this floor is the whole of the frame-rate cap:
/// an animation that answers "now" on every ask draws sixty frames a second
/// and not as many as the loop can spin.
pub const STEP: f64 = 1.0 / 60.0;

/// The viewport's logical size in whole pixels, which is what a screen lays
/// out in.
pub(crate) fn logical(viewport: &Viewport) -> (u32, u32) {
    let size = viewport.logical_size();
    (size.width.round() as u32, size.height.round() as u32)
}

/// The scale a window this many pixels tall lays out at. The one --scale
/// asks for wins, and otherwise it is the one the compositor states for
/// the window's output.
///
/// Every screen is drawn for a frame at least [`CANVAS_HEIGHT`] logical
/// pixels tall. A 768-line TV states a scale of 1, which would leave a
/// frame of 768, where the banner loses its logo and a movie's page its
/// rows. So where the stated scale leaves a shorter frame, the window takes
/// the scale that fits the whole canvas in its height, which is the scale
/// the idle screen and the player's display draw at on every output. A
/// window with no height yet has no such scale, and keeps the stated one.
/// The surface of such a window is 1 pixel tall, so 1 is no height either.
pub(crate) fn scale(asked: Option<f32>, stated: f32, height: u32) -> f32 {
    let whole = height as f32 / CANVAS_HEIGHT;
    match asked {
        Some(asked) => asked,
        None if height <= 1 => stated,
        None => stated.min(whole),
    }
}

impl<S: Screen> Ready<S> {
    /// The scale this window lays out at now, from its current height.
    pub(crate) fn scale(&self) -> f32 {
        scale(
            self.scale,
            self.window.scale_factor() as f32,
            self.window.inner_size().height,
        )
    }

    /// Hand one key to the screen. The answer is true when the key ends the
    /// run. Both the keyboard and the script arrive here, so the key that
    /// ends a run is decided once for the two of them.
    pub(crate) fn press(&mut self, name: &str) -> bool {
        if name == QUIT {
            return true;
        }
        // The screen's clock moves before the key lands. A screen at rest
        // draws no frames, so its clock stands at the last frame, which
        // can be seconds old, and a motion the key starts would begin in
        // the past and land fully run on its first frame. Before the first
        // frame there is no clock, and the key waits on nothing.
        if let Some(start) = self.start {
            self.screen.tick(start.elapsed().as_secs_f64());
        }
        // A press that changes the screen makes the frame on the glass
        // stale and drops the second the screen named before it. A press
        // that changes nothing, such as an arrow at the edge of the
        // keyboard grid, leaves both alone and draws no frame.
        if self.screen.key(name) {
            self.scheduled = None;
            self.stale = true;
        }
        false
    }

    /// Write the numbers and leave the loop.
    pub(crate) fn stop(&mut self, event_loop: &ActiveEventLoop) {
        self.finish();
        event_loop.exit();
    }

    /// Build, draw, capture, and present one frame.
    pub(crate) fn frame(&mut self, event_loop: &ActiveEventLoop) {
        let loop_start = std::time::Instant::now();
        let at = match self.start {
            Some(start) => start.elapsed().as_secs_f64(),
            None => {
                self.start = Some(loop_start);
                self.stats
                    .first_frame(millis(self.launched.elapsed()) / 1000.0);
                0.0
            }
        };

        self.screen.tick(at);

        for key in self.timeline.due(at) {
            if self.press(&key) {
                self.stop(event_loop);
                return;
            }
        }
        self.stats.sample_rss(at);
        crate::metrics::set_art_cache_bytes(self.screen.art_cache_bytes());

        if self.resized {
            let size = self.window.inner_size();
            let (width, height) = (size.width.max(1), size.height.max(1));
            self.viewport = Viewport::with_physical_size(Size::new(width, height), self.scale());
            self.screen
                .scaled(logical(&self.viewport), self.viewport.scale_factor());
            configure(&self.surface, &self.device, self.format, width, height);
            if let Some(renderer) = self.painter.resized(height) {
                self.renderer = renderer;
            }
            self.stats.resized((width, height));
            self.resized = false;
        }

        // Nothing under a cover is drawn. The keys, the resize, and the
        // deadline above and below still ran, so a scripted run under a
        // cover ends on time, and the glass stays stale, so the uncover
        // draws one frame with everything that changed.
        if self.screen.covered() {
            if self.timeline.past_deadline(at) {
                self.stop(event_loop);
            }
            return;
        }

        // This frame is the one the schedule asked for, so the schedule is
        // spent and the next pass asks the screen again. It draws every fold
        // so far, so the glass is current again.
        self.scheduled = None;
        self.stale = false;
        self.drawn = at;

        let frame = match self.surface.get_current_texture() {
            Ok(frame) => frame,
            Err(wgpu::SurfaceError::OutOfMemory) => {
                eprintln!("surface out of memory");
                self.stop(event_loop);
                return;
            }
            // The compositor holds every buffer, because it is busy or stopped.
            // A new client would get no frame either, so this one keeps its
            // picture and tries again. The price is that a swapchain that times
            // out forever, under a compositor that works, never ends the
            // process. wgpu waited for a second, so the tries don't spin.
            Err(wgpu::SurfaceError::Timeout) => {
                self.marks.mark();
                self.stale = true;
                return;
            }
            // The surface no longer fits the window, or the GPU is gone. The
            // next frame configures the surface again. If that never helps,
            // the guard ends the process.
            Err(error) => {
                if !self.failing {
                    eprintln!("media-browser: getting a frame to draw: {error}");
                }
                self.failing = true;
                self.resized = true;
                self.stale = true;
                return;
            }
        };
        self.failing = false;

        // The clock starts after the swapchain image is in hand, so the frame
        // time measures the work of a frame and not the wait for the display.
        let build_start = std::time::Instant::now();
        let view = frame
            .texture
            .create_view(&wgpu::TextureViewDescriptor::default());

        let mut interface = UserInterface::build(
            self.screen.view(),
            self.viewport.logical_size(),
            std::mem::take(&mut self.cache),
            &mut self.renderer,
        );

        let mut messages = Vec::new();
        self.events.push(Event::Window(
            window::Event::RedrawRequested(Instant::now()),
        ));
        let _ = interface.update(
            &self.events,
            mouse::Cursor::Unavailable,
            &mut self.renderer,
            &mut self.clipboard,
            &mut messages,
        );
        self.events.clear();

        interface.draw(
            &mut self.renderer,
            &Theme::Dark,
            &renderer::Style::default(),
            mouse::Cursor::Unavailable,
        );
        self.cache = interface.into_cache();

        for message in messages {
            self.screen.update(message);
        }

        let background = self.screen.background();
        // The frame is built. A capture writes a file and blocks on a readback,
        // so the clock stops here and starts again for the submit.
        let drawn_ms = millis(build_start.elapsed());

        let captured = self.capture(at, background);

        let submit_start = std::time::Instant::now();
        if !captured {
            let _ = self
                .renderer
                .present(Some(background), self.format, &view, &self.viewport);
        }
        // The frame time is the work of a frame: build the interface, draw it,
        // and submit the commands. It stops before the surface is presented,
        // because that call waits for the compositor and measures the screen's
        // rate rather than this program's cost.
        let build_ms = drawn_ms + millis(submit_start.elapsed());

        frame.present();
        self.marks.mark();

        // A captured frame draws twice and blocks on a readback, so it says
        // nothing about the cost of a frame and stays out of the numbers.
        self.stats
            .frame(build_ms, millis(loop_start.elapsed()), !captured);
        // The histogram takes every drawn frame, captures included: a
        // capture is a real frame on the glass, and the count of samples
        // a scrape sees is itself the read of a covered screen, which
        // draws none.
        crate::metrics::record_frame_seconds(build_ms / 1000.0);

        if self.timeline.past_deadline(at) || self.captured_everything() {
            self.stop(event_loop);
        }
    }

    /// Set the pace of the loop, and ask for the frame that pace calls for.
    ///
    /// The loop sleeps until the earliest second anything is due, so a screen
    /// at rest builds one frame a change rather than one a display refresh. A
    /// second the screen has already named holds until the clock reaches it.
    /// The screen is asked for its next change after the frame on the glass,
    /// and not after the clock, for the reason [`screen_due`] gives.
    pub(crate) fn pace(&mut self, event_loop: &ActiveEventLoop) {
        // Before the first frame there is no clock to schedule against, and
        // the first frame is what starts it.
        let Some(start) = self.start else {
            event_loop.set_control_flow(ControlFlow::Poll);
            self.window.request_redraw();
            return;
        };

        let at = start.elapsed().as_secs_f64();
        if let Some(fault) = self.fault.take_if(|fault| at >= fault.at) {
            fault.strike(&self.device);
        }
        // A covered screen's own schedule is not asked for, and the stale
        // glass does not wake the loop: a frame under the cover reaches
        // nobody. The script, the deadline, and the captures still do.
        let covered = self.screen.covered();
        let screen_next = screen_due(&self.screen, self.scheduled, covered, self.drawn);
        self.scheduled = None;

        // The wake is the earliest second anything is due: a stale frame is
        // due now, and after it the screen's own change, the next script key,
        // the deadline, or the next capture. The harness's own seconds come
        // from forward-only cursors, so they are asked again on every pass,
        // and only the screen's answer is held. The floor holds every answer
        // at least [`STEP`] after the last frame, which is the frame-rate
        // cap: a burst of folds coalesces to sixty frames a second and no
        // press waits past the next one.
        let stale_now = (self.stale && !covered).then_some(at);
        let next = [
            stale_now,
            screen_next,
            self.timeline.next_due(),
            self.next_capture(),
            self.fault.map(|fault| fault.at),
        ]
        .into_iter()
        .flatten()
        .min_by(f64::total_cmp)
        .map(|next| next.max(self.drawn + STEP));

        // After a failed try the surface is configured again, but not at once.
        // A lost device fails every try, and without `STEP` between them the
        // loop would use a whole core until the guard ends the process.
        let wake = timeline::wake(self.resized && !self.failing, at, next);
        // Under a film the browser draws nothing on purpose, so its picture
        // can be out of date for hours and is still not an old one.
        if covered || (wake != Wake::Now && !self.failing) {
            self.marks.mark();
        }
        match wake {
            Wake::Now => {
                event_loop.set_control_flow(ControlFlow::Poll);
                self.window.request_redraw();
            }
            Wake::At(next) => {
                self.scheduled = screen_next;
                event_loop.set_control_flow(ControlFlow::WaitUntil(
                    start + std::time::Duration::from_secs_f64(next),
                ));
            }
            Wake::Never => event_loop.set_control_flow(ControlFlow::Wait),
        }
    }

    /// Write this frame to a file, if a capture is due at this second. The
    /// answer is whether one was written.
    ///
    /// `Renderer::screenshot` renders the frame that was just drawn into an
    /// offscreen texture and reads it back as RGBA. It is iced's own path off
    /// the GPU, and it draws the same layers the surface would get. The
    /// surface itself is left alone on a capture frame, because one drawn
    /// frame must not be submitted twice.
    fn capture(&mut self, at: f64, background: Color) -> bool {
        let Some(path) = self.captures.as_mut().and_then(|captures| captures.due(at)) else {
            return false;
        };

        let pixels = self.renderer.screenshot(&self.viewport, background);
        let size = self.viewport.physical_size();
        capture::write_png(&path, size.width, size.height, &pixels);
        eprintln!("captured {} at {at:.3}s", path.display());
        true
    }

    /// The second of the next capture, folded into the wake time.
    fn next_capture(&self) -> Option<f64> {
        self.captures.as_ref().and_then(Captures::next_due)
    }

    /// Whether the run has taken every capture it asked for, which ends it.
    fn captured_everything(&self) -> bool {
        self.captures.as_ref().is_some_and(Captures::taken)
    }

    /// Write the statistics file once, whichever way the run ends.
    pub(crate) fn finish(&mut self) {
        if self.finished {
            return;
        }
        self.finished = true;
        self.stats.art_counts(self.screen.art_counts());
        self.stats.index_size(self.screen.index_size());
        if let Some(path) = &self.stats_path {
            self.stats.write(path);
        }
    }
}

/// The second the screen next changes after the frame on the glass,
/// which drew at `drawn`, for the pace of the loop. A second the screen
/// already named holds, and a covered screen names none.
///
/// The loop asks after the work of a frame, so the clock reads later than
/// `drawn`, and a motion can end in between. Asked at the clock, the
/// screen answers that nothing moves, and the glass keeps the frame that
/// drew the motion short of its end until the next second the screen
/// schedules, such as the breath of the focus outline three seconds
/// later. Asked at `drawn`, the screen answers that the frame on the
/// glass is still in motion, and the loop draws one more frame, at or
/// after the end.
pub(crate) fn screen_due<S: Screen>(
    screen: &S,
    scheduled: Option<f64>,
    covered: bool,
    drawn: f64,
) -> Option<f64> {
    match scheduled {
        _ if covered => None,
        Some(scheduled) => Some(scheduled),
        None => screen.next_frame(drawn),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use iced_wgpu::Renderer;
    use iced_winit::core::Element;

    // A screen with one motion that runs until `ends`. It asks for every
    // frame while the motion runs and for none after it, the way the
    // browser's outline does.
    struct Moving {
        ends: f64,
    }

    impl Screen for Moving {
        type Message = ();

        fn key(&mut self, _name: &str) -> bool {
            true
        }

        fn tick(&mut self, _at: f64) {}

        fn view(&self) -> Element<'_, (), Theme, Renderer> {
            iced_widget::Space::new().into()
        }

        fn next_frame(&self, at: f64) -> Option<f64> {
            (at < self.ends).then_some(at)
        }
    }

    // The loop asks for the next frame after the work of the last one, so
    // the clock can pass the end of a motion while that frame is drawn.
    // The frame on the glass then shows the motion short of its end, so a
    // frame drawn before the end is due another, whatever the clock reads
    // when the loop asks. A frame drawn at the end or after it shows the
    // motion whole.
    #[test]
    fn a_frame_drawn_before_a_motion_ends_is_due_another() {
        let moving = Moving { ends: 1.01 };
        let cases = [(1.0, Some(1.0)), (1.01, None), (1.03, None)];
        for (drawn, due) in cases {
            assert_eq!(screen_due(&moving, None, false, drawn), due, "{drawn}");
        }
    }

    // An output's size in pixels and the scale the compositor states for it,
    // with the scale and the logical size the browser lays out at.
    type Output = ((u32, u32), f32, f32, (u32, u32));

    const OUTPUTS: [Output; 10] = [
        ((1920, 1080), 1.0, 1.0, (1920, 1080)),
        ((3840, 2160), 2.0, 2.0, (1920, 1080)),
        ((3840, 2160), 1.0, 1.0, (3840, 2160)),
        ((3840, 1600), 1.0, 1.0, (3840, 1600)),
        ((3840, 1600), 2.0, 1600.0 / 1080.0, (2592, 1080)),
        ((2560, 1440), 1.0, 1.0, (2560, 1440)),
        ((1366, 768), 1.0, 768.0 / 1080.0, (1921, 1080)),
        ((1280, 720), 1.0, 720.0 / 1080.0, (1920, 1080)),
        ((1024, 768), 1.0, 768.0 / 1080.0, (1440, 1080)),
        ((1920, 1080), 2.0, 1.0, (1920, 1080)),
    ];

    #[test]
    fn a_short_output_lays_out_the_whole_canvas_and_a_tall_one_keeps_its_scale() {
        for (size, stated, expected, frame) in OUTPUTS {
            let scale = scale(None, stated, size.1);
            let viewport = Viewport::with_physical_size(Size::new(size.0, size.1), scale);
            assert_eq!(scale, expected, "{size:?} at {stated}");
            assert_eq!(logical(&viewport), frame, "{size:?} at {stated}");
        }
    }

    #[test]
    fn the_scale_a_run_asks_for_wins_on_every_output() {
        for (size, stated, ..) in OUTPUTS {
            assert_eq!(scale(Some(1.25), stated, size.1), 1.25, "{size:?}");
        }
    }

    #[test]
    fn a_window_with_no_height_keeps_the_stated_scale() {
        // The surface of a window with no height is 1 pixel tall.
        for height in [0, 1] {
            assert_eq!(scale(None, 2.0, height), 2.0, "{height}");
        }
    }

    #[test]
    fn a_named_second_holds_and_a_covered_screen_names_none() {
        let moving = Moving { ends: 1.01 };
        assert_eq!(screen_due(&moving, Some(4.0), false, 1.0), Some(4.0));
        assert_eq!(screen_due(&moving, Some(4.0), true, 1.0), None);
        assert_eq!(screen_due(&moving, None, true, 1.0), None);
    }
}
