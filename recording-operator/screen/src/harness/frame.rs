//! The frame loop: when the loop wakes, and what one frame does.

use iced_wgpu::graphics::Viewport;
use iced_wgpu::wgpu;
use iced_winit::core::{Event, Size, Theme, mouse, renderer, window};
use iced_winit::runtime::user_interface::UserInterface;
use iced_winit::winit::event_loop::{ActiveEventLoop, ControlFlow};

use super::graphics::configure;
use super::{Ready, Screen};

/// The shortest time between two frames, in seconds. Only the meters need
/// more than one frame a second. `control` sends levels at most every 50 ms,
/// so a faster rate would show nothing new but a smoother fall.
pub const STEP: f64 = 1.0 / 20.0;

/// How long the loop waits for the redraw that it asked winit for. winit
/// wakes the loop for it. A window that isn't configured yet gets none, and
/// then the loop asks again.
const PATIENCE: std::time::Duration = std::time::Duration::from_millis(50);

/// When the loop draws next.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Wake {
    Now,
    /// At this second of the run.
    At(f64),
    /// When a message arrives.
    OnMessage,
}

/// Chooses when to draw. `changed` means that the window is out of date,
/// `last` is the second of the last try to draw it, and `due` has the seconds at which
/// something is scheduled.
pub fn wake(at: f64, last: f64, changed: bool, due: impl IntoIterator<Item = f64>) -> Wake {
    let next = changed
        .then_some(at)
        .into_iter()
        .chain(due)
        .min_by(f64::total_cmp)
        .map(|next| next.max(last + STEP));
    match next {
        Some(next) if next <= at => Wake::Now,
        Some(next) => Wake::At(next),
        None => Wake::OnMessage,
    }
}

impl<S: Screen> Ready<S> {
    /// Ends the run as asked for.
    pub(super) fn stop(&mut self, event_loop: &ActiveEventLoop) {
        self.stopped = true;
        event_loop.exit();
    }

    /// Reads the screen's sources and chooses when to draw. It runs on
    /// every wake and not only in a frame, because a compositor can stop
    /// asking a covered window for frames.
    pub(super) fn pace(&mut self, event_loop: &ActiveEventLoop) {
        // The screen's clock starts with the first frame.
        let Some(start) = self.start else {
            self.graphics.window.request_redraw();
            event_loop.set_control_flow(ControlFlow::wait_duration(PATIENCE));
            return;
        };
        let at = start.elapsed().as_secs_f64();
        if self.quit_after.is_some_and(|limit| at >= limit) {
            self.stop(event_loop);
            return;
        }

        self.changed |= self.screen.pump(at);
        #[cfg(feature = "capture")]
        if let Some(fault) = self.fault.take_if(|fault| at >= fault.at) {
            fault.strike(&self.graphics.device);
        }
        let due = [
            self.screen.next_frame(self.last_frame_at),
            self.quit_after,
            self.next_capture(),
            self.next_fault(),
        ];
        let due = due.into_iter().flatten();
        let changed = self.changed || self.resized;
        if !changed && due.clone().all(|due| due > at) {
            self.marks.mark();
        }
        let next = wake(at, self.tried_at, changed, due);
        event_loop.set_control_flow(match next {
            Wake::Now => {
                self.graphics.window.request_redraw();
                ControlFlow::wait_duration(PATIENCE)
            }
            Wake::At(next) => {
                ControlFlow::WaitUntil(start + std::time::Duration::from_secs_f64(next))
            }
            Wake::OnMessage => ControlFlow::Wait,
        });
    }

    /// Draws one frame, and writes it to a file when a capture is due.
    pub(super) fn frame(&mut self, event_loop: &ActiveEventLoop) {
        let start = *self.start.get_or_insert_with(std::time::Instant::now);
        let at = start.elapsed().as_secs_f64();
        self.tried_at = at;
        if self.resized {
            self.resize();
        }
        let surface = match self.graphics.surface.get_current_texture() {
            Ok(surface) => surface,
            Err(wgpu::SurfaceError::OutOfMemory) => {
                eprintln!("studio-screen: the window surface is out of memory");
                self.stop(event_loop);
                return;
            }
            // The surface no longer fits the window, or the GPU is gone. The
            // next frame configures the surface again, one `STEP` later. If
            // that never helps, the guard ends the process. That includes a
            // timeout, when a stalled compositor holds every buffer. The other
            // screens wait for it, but an old picture here can say Ready while a
            // session runs, so this one starts again.
            Err(error) => {
                if !self.failing {
                    eprintln!("studio-screen: getting a frame to draw: {error}");
                }
                self.failing = true;
                self.resized = true;
                return;
            }
        };
        self.failing = false;
        self.last_frame_at = at;
        self.changed = false;
        self.screen.tick(at);

        let mut interface = UserInterface::build(
            self.screen.view(),
            self.viewport.logical_size(),
            std::mem::take(&mut self.cache),
            &mut self.graphics.renderer,
        );
        // A canvas draws nothing until it has seen a redraw request.
        let _ = interface.update(
            &[Event::Window(window::Event::RedrawRequested(
                iced_winit::core::time::Instant::now(),
            ))],
            mouse::Cursor::Unavailable,
            &mut self.graphics.renderer,
            &mut self.clipboard,
            &mut Vec::new(),
        );
        interface.draw(
            &mut self.graphics.renderer,
            &Theme::Dark,
            &renderer::Style::default(),
            mouse::Cursor::Unavailable,
        );
        self.cache = interface.into_cache();

        if !self.capture(at) {
            let view = surface
                .texture
                .create_view(&wgpu::TextureViewDescriptor::default());
            let _ = self.graphics.renderer.present(
                Some(self.screen.background()),
                self.graphics.format,
                &view,
                &self.viewport,
            );
        }
        surface.present();
        self.marks.mark();
        if self.captured_everything() {
            self.stop(event_loop);
        }
    }

    fn resize(&mut self) {
        let size = self.graphics.window.inner_size();
        let (width, height) = (size.width.max(1), size.height.max(1));
        self.viewport = Viewport::with_physical_size(
            Size::new(width, height),
            self.graphics.window.scale_factor() as f32,
        );
        self.screen.resize(self.viewport.logical_size());
        configure(
            &self.graphics.surface,
            &self.graphics.device,
            self.graphics.format,
            width,
            height,
        );
        self.resized = false;
    }

    /// Writes this frame to a PNG file if a capture is due, and returns
    /// whether it did. The renderer draws such a frame into a texture that
    /// it can read back, and not into the window.
    #[cfg(feature = "capture")]
    fn capture(&mut self, at: f64) -> bool {
        let Some(path) = self.captures.as_mut().and_then(|captures| captures.due(at)) else {
            return false;
        };
        let background = self.screen.background();
        let pixels = self
            .graphics
            .renderer
            .screenshot(&self.viewport, background);
        let size = self.viewport.physical_size();
        super::capture::write_png(&path, size.width, size.height, &pixels);
        eprintln!("captured {} at {at:.3}s", path.display());
        true
    }

    #[cfg(not(feature = "capture"))]
    fn capture(&mut self, _at: f64) -> bool {
        false
    }

    #[cfg(feature = "capture")]
    fn next_capture(&self) -> Option<f64> {
        self.captures.as_ref()?.next_due()
    }

    #[cfg(not(feature = "capture"))]
    fn next_capture(&self) -> Option<f64> {
        None
    }

    #[cfg(feature = "capture")]
    fn next_fault(&self) -> Option<f64> {
        Some(self.fault?.at)
    }

    #[cfg(not(feature = "capture"))]
    fn next_fault(&self) -> Option<f64> {
        None
    }

    #[cfg(feature = "capture")]
    fn captured_everything(&self) -> bool {
        self.captures
            .as_ref()
            .is_some_and(super::capture::Captures::taken)
    }

    #[cfg(not(feature = "capture"))]
    fn captured_everything(&self) -> bool {
        false
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_page_that_nothing_changes_waits_for_a_message() {
        assert_eq!(wake(10.0, 0.0, false, []), Wake::OnMessage);
    }

    #[test]
    fn a_change_is_drawn_now() {
        assert_eq!(wake(10.0, 0.0, true, [60.0]), Wake::Now);
    }

    #[test]
    fn changes_in_a_burst_wait_for_the_step() {
        assert_eq!(wake(10.01, 10.0, true, []), Wake::At(10.0 + STEP));
        assert_eq!(wake(10.0 + STEP, 10.0, true, []), Wake::Now);
    }

    #[test]
    fn the_loop_sleeps_until_the_first_thing_that_is_due() {
        assert_eq!(wake(10.0, 9.0, false, [15.0, 12.5]), Wake::At(12.5));
        assert_eq!(wake(12.5, 9.0, false, [15.0, 12.5]), Wake::Now);
    }

    #[test]
    fn a_motion_is_drawn_at_the_step() {
        assert_eq!(wake(10.0, 10.0, false, [10.0]), Wake::At(10.0 + STEP));
    }
}
