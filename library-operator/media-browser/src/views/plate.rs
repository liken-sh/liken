// A plate of one color that draws over the art of its own layer, such as the
// plate of a pill over a still. Inside one layer the renderer draws every
// image after every mesh, so a filled rectangle would draw under the still.
// The plate is therefore a picture of one texel, stretched over its bounds.

use std::cell::RefCell;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_widget::core::Bytes;
use iced_widget::image::Handle;
use iced_winit::core::{Color, Point, Rectangle, Size};

use super::pixels;

// How many plates are kept: more than one frame draws.
const KEPT: usize = 8;

thread_local! {
    // The last plates. A frame draws pills and the two parts of a bar, each in
    // one color, and the renderer uploads a kept picture once.
    static LAST: RefCell<Vec<(Color, Handle)>> = const { RefCell::new(Vec::new()) };
}

/// Fill these bounds with this color, on whole panel pixels.
pub fn fill(frame: &mut canvas::Frame<Renderer>, bounds: Rectangle, color: Color) {
    let density = pixels::density();
    let across = pixels::index(bounds.x + bounds.width) - pixels::index(bounds.x);
    let down = pixels::index(bounds.y + bounds.height) - pixels::index(bounds.y);
    if across < 1.0 || down < 1.0 {
        return;
    }
    let whole = Rectangle::new(
        Point::new(pixels::grid(bounds.x), pixels::grid(bounds.y)),
        Size::new(across / density, down / density),
    );
    frame.draw_image(whole, canvas::Image::new(texel(color)));
}

// The picture of one color, kept or built now.
fn texel(color: Color) -> Handle {
    LAST.with(|last| {
        let mut last = last.borrow_mut();
        if let Some((_, handle)) = last.iter().find(|(held, _)| *held == color) {
            return handle.clone();
        }
        let pixels = Bytes::from_owner(encode(premultiplied(color)));
        let handle = Handle::from_rgba(1, 1, pixels);
        if last.len() == KEPT {
            last.remove(0);
        }
        last.push((color, handle.clone()));
        handle
    })
}

/// The color as linear light with its alpha multiplied in.
pub(super) fn premultiplied(color: Color) -> [f32; 4] {
    let [r, g, b, a] = color.into_linear();
    [r * a, g * a, b * a, a]
}

/// One texel as the renderer's image atlas holds it: the color in sRGB with
/// the alpha apart, because the atlas decodes sRGB and the image shader
/// multiplies the alpha in again when it blends.
pub(super) fn encode([r, g, b, a]: [f32; 4]) -> [u8; 4] {
    let alpha = (a * 255.0).round().clamp(0.0, 255.0);
    let straight = |channel: f32| match alpha > 0.0 {
        true => (channel.max(0.0) * 255.0 / alpha).min(1.0),
        false => 0.0,
    };
    let srgb = |channel: f32| (to_srgb(straight(channel)) * 255.0).round() as u8;
    [srgb(r), srgb(g), srgb(b), alpha as u8]
}

fn to_srgb(linear: f32) -> f32 {
    match linear <= 0.003_130_8 {
        true => linear * 12.92,
        false => 1.055 * linear.powf(1.0 / 2.4) - 0.055,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_texel_is_its_color_rounded_once() {
        let cases = [
            (Color::from_rgba8(230, 126, 34, 0.5), [230, 126, 34, 128]),
            (Color::from_rgba(0.0, 0.0, 0.0, 0.9), [0, 0, 0, 230]),
            (Color::TRANSPARENT, [0, 0, 0, 0]),
        ];
        for (color, texel) in cases {
            assert_eq!(encode(premultiplied(color)), texel, "{color:?}");
        }
    }

    #[test]
    fn one_color_is_one_picture() {
        let (first, other) = (Color::BLACK, Color::WHITE);
        let id = texel(first).id();
        assert_eq!(texel(first).id(), id);
        assert_ne!(texel(other).id(), id);
        assert_eq!(texel(first).id(), id);
    }
}
