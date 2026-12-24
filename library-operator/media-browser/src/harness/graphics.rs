// The window and the graphics device the frame loop draws through, kept apart
// from the loop itself.

use std::sync::Arc;

use iced_wgpu::graphics::{Antialiasing, Shell};
use iced_wgpu::{Engine, Renderer, wgpu};
use iced_winit::core::{Font, Pixels};
use iced_winit::winit;

use liken_iced::screen::CANVAS_HEIGHT;
use winit::event_loop::ActiveEventLoop;

/// Everything that exists only after the compositor gives the process a window.
pub struct Graphics {
    pub window: Arc<winit::window::Window>,
    pub device: wgpu::Device,
    pub surface: wgpu::Surface<'static>,
    pub format: wgpu::TextureFormat,
    pub renderer: Renderer,
    pub painter: Painter,
    pub backend: String,
    pub adapter: String,
    /// Whether wgpu draws with OpenGL.
    pub gl: bool,
    pub size: (u32, u32),
}

/// How the shapes on a window this many pixels tall are smoothed, or
/// nothing to fill whole pixels only.
///
/// A window shorter than the canvas draws every shape smaller than it was
/// designed, and a stroke under a pixel wide then covers no pixel's centre
/// in places. The turned words of the rail and the franchise map are
/// shapes, so they lost strokes and whole dashes there. A window as tall as
/// the canvas or taller keeps its pixels as they are, and saves the
/// multisampled target, which is four times the window.
pub(crate) fn antialiasing(height: u32) -> Option<Antialiasing> {
    ((height as f32) < CANVAS_HEIGHT).then_some(Antialiasing::MSAAx4)
}

/// What a renderer is built from, kept for the life of the window. The
/// smoothing is fixed when a renderer is built, so a window that changes to
/// a height with another smoothing gets another renderer.
pub struct Painter {
    adapter: wgpu::Adapter,
    device: wgpu::Device,
    queue: wgpu::Queue,
    format: wgpu::TextureFormat,
    antialiasing: Option<Antialiasing>,
}

impl Painter {
    fn renderer(&self) -> Renderer {
        let engine = Engine::new(
            &self.adapter,
            self.device.clone(),
            self.queue.clone(),
            self.format,
            self.antialiasing,
            Shell::headless(),
        );
        Renderer::new(engine, Font::default(), Pixels::from(16))
    }

    /// The renderer for a window that is now this many pixels tall, or
    /// nothing when the one it has still fits.
    pub fn resized(&mut self, height: u32) -> Option<Renderer> {
        let antialiasing = antialiasing(height);
        if antialiasing == self.antialiasing {
            return None;
        }
        self.antialiasing = antialiasing;
        Some(self.renderer())
    }
}

/// Ask the compositor for a window. The answer is `None` when it gave
/// none, and the watchdog reads that as a client with nothing to draw on.
///
/// The window asks for no name of its own. `liken`'s compositor places a
/// client on a screen by the Wayland socket the display claim delivered,
/// so the app-id decides nothing.
fn window(event_loop: &ActiveEventLoop, size: (u32, u32)) -> Option<Arc<winit::window::Window>> {
    let attributes = winit::window::WindowAttributes::default()
        .with_title("liken media browser")
        // A kiosk client draws no title bar. winit's Wayland
        // backend draws one otherwise, and it takes 35 rows off
        // the surface the compositor gave the window.
        .with_decorations(false)
        .with_inner_size(winit::dpi::PhysicalSize::new(size.0, size.1));

    match event_loop.create_window(attributes) {
        Ok(window) => Some(Arc::new(window)),
        Err(error) => {
            eprintln!("media-browser: the compositor gave no window: {error}");
            None
        }
    }
}

/// Open the window, pick an adapter, and build the renderer that draws into it.
///
/// a compositor that gives no window answers `None` here, so the run
/// leaves the watchdog counting and the kubelet reads the exit code the
/// watchdog states.
pub fn open(event_loop: &ActiveEventLoop, size: (u32, u32)) -> Option<Graphics> {
    let window = window(event_loop, size)?;

    let physical = window.inner_size();
    let instance = wgpu::Instance::new(&wgpu::InstanceDescriptor {
        backends: wgpu::Backends::from_env().unwrap_or_default(),
        ..Default::default()
    });
    let surface = instance
        .create_surface(window.clone())
        .expect("create surface");

    let (format, adapter, device, queue) = block_on(async {
        let adapter = wgpu::util::initialize_adapter_from_env_or_default(&instance, Some(&surface))
            .await
            .expect("no wgpu adapter for this surface");

        let capabilities = surface.get_capabilities(&adapter);
        let (device, queue) = adapter
            .request_device(&wgpu::DeviceDescriptor {
                label: None,
                required_features: adapter.features() & wgpu::Features::default(),
                required_limits: wgpu::Limits::default(),
                memory_hints: wgpu::MemoryHints::MemoryUsage,
                trace: wgpu::Trace::Off,
                experimental_features: wgpu::ExperimentalFeatures::disabled(),
            })
            .await
            .expect("request device");

        // There is no callback for a lost device. It would end the process at
        // once, also under a film, and the new window could cover the film. The
        // guard ends it when the browser has a picture to draw and can't.

        let format = capabilities
            .formats
            .iter()
            .copied()
            .find(wgpu::TextureFormat::is_srgb)
            .or_else(|| capabilities.formats.first().copied())
            .expect("no surface format");

        (format, adapter, device, queue)
    });

    // Cage takes the next free `wayland-N`, which is not `wayland-1` when
    // another compositor already holds that name, so the local script reads the
    // name out of this line rather than guessing it.
    println!(
        "wayland: {}",
        std::env::var("WAYLAND_DISPLAY").unwrap_or_else(|_| "none".into())
    );

    let info = adapter.get_info();
    eprintln!(
        "wgpu: {:?} on {} ({:?}), surface {:?} at {}x{}",
        info.backend, info.name, info.device_type, format, physical.width, physical.height
    );

    configure(
        &surface,
        &device,
        format,
        physical.width.max(1),
        physical.height.max(1),
    );

    let painter = Painter {
        adapter,
        device: device.clone(),
        queue,
        format,
        antialiasing: antialiasing(physical.height),
    };

    Some(Graphics {
        window,
        device,
        surface,
        format,
        renderer: painter.renderer(),
        painter,
        backend: format!("{:?}", info.backend),
        adapter: info.name.clone(),
        gl: info.backend == wgpu::Backend::Gl,
        size: (physical.width.max(1), physical.height.max(1)),
    })
}

/// Point the swapchain at a size. Every resize runs through here.
pub fn configure(
    surface: &wgpu::Surface<'static>,
    device: &wgpu::Device,
    format: wgpu::TextureFormat,
    width: u32,
    height: u32,
) {
    surface.configure(
        device,
        &wgpu::SurfaceConfiguration {
            usage: wgpu::TextureUsages::RENDER_ATTACHMENT,
            format,
            width,
            height,
            // Mailbox rather than FIFO, because of what acquire does on a
            // hidden Wayland surface: FIFO waits in mesa's poll for a buffer
            // release the compositor never sends while a film covers the
            // screen, and the whole loop stops with it, bus and all. Mailbox
            // keeps spare images, so acquire never waits on the compositor.
            // The loop's own pace is what caps the rate instead: it never
            // asks for frames faster than `frame::STEP`.
            present_mode: wgpu::PresentMode::AutoNoVsync,
            alpha_mode: wgpu::CompositeAlphaMode::Auto,
            view_formats: vec![],
            desired_maximum_frame_latency: 2,
        },
    );
}

/// Wait for one future on this thread. Only wgpu's setup is asynchronous here,
/// and the futures crate ships its executor behind a feature iced does not
/// enable, so the harness parks the thread and lets the waker unpark it.
fn block_on<F: Future>(future: F) -> F::Output {
    struct Unpark(std::thread::Thread);

    impl std::task::Wake for Unpark {
        fn wake(self: Arc<Self>) {
            self.0.unpark();
        }
    }

    let waker = std::task::Waker::from(Arc::new(Unpark(std::thread::current())));
    let mut context = std::task::Context::from_waker(&waker);
    // The future never moves after this point, and it lives on this stack
    // frame until it resolves, so pinning it here is sound.
    let mut future = std::pin::pin!(future);

    loop {
        match future.as_mut().poll(&mut context) {
            std::task::Poll::Ready(output) => return output,
            std::task::Poll::Pending => std::thread::park(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_window_shorter_than_the_canvas_smooths_its_shapes() {
        for (height, smooth) in [
            (720, true),
            (768, true),
            (1079, true),
            (1080, false),
            (1600, false),
            (2160, false),
        ] {
            assert_eq!(antialiasing(height).is_some(), smooth, "{height}");
        }
    }
}
