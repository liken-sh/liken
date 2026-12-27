// A page's canvases in the order the renderer draws them. The order is a
// type because of a renderer rule: inside one layer it draws every mesh,
// then every image, then every text, whatever order the canvas drew them
// in, so a fill drawn over a backdrop is painted under it. Each canvas of
// a stack is a layer of its own, and the stack gives the page its depth.

use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::{Stack, canvas};
use iced_winit::core::{Color, Element, Length, Rectangle, Theme, mouse};

use super::footing::Footing;
use super::{curtain, extent};
use crate::art::Art;
use crate::look;

/// One page as its layers: the composed ground, everything the screen draws
/// over it, and the departing layer of the loading state over both. The dim
/// of the room and the curtain's own front are the frame's layers over this
/// page, because the dim covers every screen and not a page alone.
pub struct Page<'a, A, F> {
    /// What the page stands on in this frame.
    pub footing: &'a Footing,
    /// The page itself, which says how far its ground has moved up.
    pub head: &'a dyn curtain::Head,
    /// The second this frame draws.
    pub at: f64,
    /// The page's own layer: its fills, its art, and its text, in that draw
    /// order.
    pub front: F,
    /// The loading state's layers over the page, where a press has put the
    /// page into that state.
    pub over: Option<curtain::Layer<'a, A>>,
}

impl<'a, A, F> Page<'a, A, F>
where
    A: Art + 'a,
    F: canvas::Program<Infallible, Theme, Renderer> + 'a,
{
    /// The page as one element, its layers in depth order. A page that waits
    /// in black for its ground draws no block, so the ground is the first
    /// thing it asks the store for.
    pub fn view(self) -> Element<'a, Infallible, Theme, Renderer> {
        let mut layers = vec![whole(Ground {
            footing: self.footing,
            head: self.head,
            at: self.at,
        })];
        if self.footing.words {
            layers.push(whole(self.front));
        }
        if let Some(over) = self.over {
            layers.push(whole(over));
        }
        Stack::with_children(layers)
            .width(Length::Fill)
            .height(Length::Fill)
            .into()
    }
}

/// The dim of the room as one layer over a whole frame. The frame draws
/// it over whatever screen is showing, so a `Play` that starts while a
/// person is on the home page or a wall dims that screen too, and under
/// the curtain's front, so the room goes down while the logo keeps the
/// brightness it pulses at.
pub fn dim<'a>(level: f32) -> Element<'a, Infallible, Theme, Renderer> {
    whole(Lights { level })
}

/// The curtain's front: the mark and the logo. It is
/// the frame's layer over the dim, and the page under it draws the
/// departing art through [`Page::over`].
pub fn front<'a, A: Art + 'a>(
    over: curtain::Layer<'a, A>,
) -> Element<'a, Infallible, Theme, Renderer> {
    whole(curtain::Front(over))
}

// One layer over the whole frame.
fn whole<'a, Q>(program: Q) -> Element<'a, Infallible, Theme, Renderer>
where
    Q: canvas::Program<Infallible, Theme, Renderer> + 'a,
{
    canvas(program)
        .width(Length::Fill)
        .height(Length::Fill)
        .into()
}

// The lowest layer: the page's ground, moved up as the page scrolls.
struct Ground<'a> {
    footing: &'a Footing,
    head: &'a dyn curtain::Head,
    at: f64,
}

impl canvas::Program<Infallible, Theme, Renderer> for Ground<'_> {
    type State = ();

    fn draw(
        &self,
        _state: &Self::State,
        renderer: &Renderer,
        _theme: &Theme,
        bounds: Rectangle,
        _cursor: mouse::Cursor,
    ) -> Vec<canvas::Geometry<Renderer>> {
        let mut frame = canvas::Frame::new(renderer, bounds.size());
        let rise = self.head.rise(bounds, self.at);
        self.footing.draw(&mut frame, bounds, rise, 1.0);
        vec![frame.into_geometry()]
    }
}

// The lights of the room, as one layer: black over the whole frame at
// the alpha the level leaves, so a room at full draws nothing and a room
// at the floor draws seven eighths black. It is a fill over the layers
// under it and not an opacity on each of them, because those layers draw
// art, text, and meshes, and one fill dims every one of them by the same
// amount.
struct Lights {
    level: f32,
}

impl canvas::Program<Infallible, Theme, Renderer> for Lights {
    type State = ();

    fn draw(
        &self,
        _state: &Self::State,
        renderer: &Renderer,
        _theme: &Theme,
        bounds: Rectangle,
        _cursor: mouse::Cursor,
    ) -> Vec<canvas::Geometry<Renderer>> {
        let mut frame = canvas::Frame::new(renderer, bounds.size());
        frame.fill_rectangle(
            bounds.position(),
            extent(bounds),
            Color {
                a: (1.0 - self.level).clamp(0.0, 1.0),
                ..look::BACKGROUND
            },
        );
        vec![frame.into_geometry()]
    }
}
