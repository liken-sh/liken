// A page's canvases in the order the renderer draws them. The order is a
// type because of a renderer rule: inside one layer it draws every mesh,
// then every image, then every text, whatever order the canvas drew them
// in, so a fill drawn over a backdrop is painted under it. Each canvas of
// a stack is a layer of its own, and the stack gives the page its depth.

use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::{Stack, canvas};
use iced_winit::core::{Color, Element, Length, Rectangle, Theme, mouse};

use super::ramp::{self, Axis};
use super::{Tone, area, curtain, extent, paint};
use crate::art::Art;
use crate::look;

// The share of the width at which the scrim gives the art back, and the
// share of that run it holds the full shade for. The shade holds across
// the whole text column and falls off over the rest, because a line that
// ends in a half-cleared scrim is a line over the art itself.
const CLEARS_AT: f32 = 0.68;
const HOLDS_TO: f32 = 0.62;

/// The ground under the part of a page that holds art of its own. A
/// series' page lays it under its episode wall, and a movie's page under
/// its rows of posters and headshots. A row runs the whole width of the
/// frame and the scrim clears by the right third of it, so without the
/// ground a caption at the right end of a row draws on the bare backdrop.
/// With it, the art never fights the backdrop and every caption reads on
/// near-black, and the backdrop still shows whole above the rows, heads
/// included.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Ground {
    /// No ground. The backdrop shows through the scrim alone.
    None,
    /// A ground from this many pixels down to the foot of the frame, with
    /// a short fade at its top edge.
    Below(f32),
}

// The height of the fade at the top edge of a ground, so the backdrop
// does not end on a hard line under the header.
const FADE: f32 = 48.0;

impl Ground {
    /// The part of these bounds the ground covers at full strength.
    pub fn of(self, bounds: Rectangle) -> Option<Rectangle> {
        match self {
            Self::None => None,
            Self::Below(top) => {
                let top = top.min(bounds.height);
                Some(area(
                    bounds.x,
                    bounds.y + top,
                    bounds.width,
                    bounds.height - top,
                ))
            }
        }
    }

    /// The band above the ground where it fades in.
    pub fn fade(self, bounds: Rectangle) -> Option<Rectangle> {
        let ground = self.of(bounds)?;
        let top = (ground.y - FADE).max(bounds.y);
        Some(area(bounds.x, top, bounds.width, ground.y - top))
    }
}

/// One page as its layers: the backdrop, the scrim over it, everything
/// the screen draws over both, and the departing layer of the loading
/// state over all three. The dim of the room and the curtain's own front
/// are the frame's layers over this page, because the dim covers every
/// screen and not a page alone.
pub struct Page<'a, A, F, G> {
    /// The library the art paths resolve against.
    pub library: &'a str,
    /// The path of the backdrop file, empty where the item has none.
    pub art: &'a str,
    /// The store the backdrop comes from.
    pub store: &'a RefCell<A>,
    /// The ground under the page's own art, where it has any, at the
    /// bounds the frame draws at. A page whose rows scroll moves its
    /// ground with them, and where its rows stand depends on the bounds.
    pub ground: G,
    /// The page itself: its fills, its art, and its text, in that draw
    /// order inside its own layer.
    pub front: F,
    /// The loading state's layers over the page, where a press has put the
    /// page into that state.
    pub over: Option<curtain::Layer<'a, A>>,
}

impl<'a, A, F, G> Page<'a, A, F, G>
where
    A: Art + 'a,
    F: canvas::Program<Infallible, Theme, Renderer> + 'a,
    G: Fn(Rectangle) -> Ground + 'a,
{
    /// The page as one element, its layers in depth order.
    pub fn view(self) -> Element<'a, Infallible, Theme, Renderer> {
        let mut layers = vec![
            whole(Backdrop {
                library: self.library,
                art: self.art,
                store: self.store,
            }),
            whole(Scrim {
                ground: self.ground,
            }),
            whole(self.front),
        ];
        if let Some(over) = self.over {
            layers.push(whole(over));
        }
        Stack::with_children(layers)
            .width(Length::Fill)
            .height(Length::Fill)
            .into()
    }
}

// One layer over the whole frame.
/// The dim of the room as one layer over a whole frame. The frame draws
/// it over whatever screen is showing, so a `Play` that starts while a
/// person is on the home page or a wall dims that screen too, and under
/// the curtain's front, so the room goes down while the logo keeps the
/// brightness it pulses at.
pub fn dim<'a>(level: f32) -> Element<'a, Infallible, Theme, Renderer> {
    whole(Lights { level })
}

/// The curtain's front: the pool of shade, the mark, and the logo. It is
/// the frame's layer over the dim, and the page under it draws the
/// departing art through [`Page::over`].
pub fn front<'a, A: Art + 'a>(
    over: curtain::Layer<'a, A>,
) -> Element<'a, Infallible, Theme, Renderer> {
    whole(curtain::Front(over))
}

/// The size a backdrop over the whole of this frame is decoded at: the
/// frame in whole logical pixels, rounded the way the harness rounds the
/// window. The prefetch asks at the window's size and the page and the
/// loading state ask at their bounds, and a different size is a second
/// decode. A 1366 by 768 panel is 1920.9 logical pixels wide, so a frame
/// cut down to whole pixels would miss the prefetched backdrop.
pub fn decode(bounds: Rectangle) -> (u32, u32) {
    (bounds.width.round() as u32, bounds.height.round() as u32)
}

fn whole<'a, Q>(program: Q) -> Element<'a, Infallible, Theme, Renderer>
where
    Q: canvas::Program<Infallible, Theme, Renderer> + 'a,
{
    canvas(program)
        .width(Length::Fill)
        .height(Length::Fill)
        .into()
}

// The lowest layer: the item's backdrop over the whole frame. The store
// is asked at the size of the frame, which is the size the prefetch asked
// for while the wall held focus, so the page finds the decode in the
// cache.
struct Backdrop<'a, A> {
    library: &'a str,
    art: &'a str,
    store: &'a RefCell<A>,
}

impl<A: Art> canvas::Program<Infallible, Theme, Renderer> for Backdrop<'_, A> {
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
        let (width, height) = decode(bounds);
        let art = self
            .store
            .borrow_mut()
            .covered(self.library, self.art, width, height);
        match art {
            Some(image) => paint(&mut frame, &image, bounds, Tone::Full),
            None => frame.fill_rectangle(bounds.position(), extent(bounds), look::BACKGROUND),
        }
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

/// How far across these bounds the scrim draws. Past it, the art is bare.
pub fn scrimmed(bounds: Rectangle) -> f32 {
    bounds.width * CLEARS_AT
}

/// One panel of shade over these bounds, dark at the left and clear
/// toward the right. One function draws every scrim, because a page and
/// the home page's banner shade their art the same way. The shade is a
/// ramp, so it draws over every mesh of its layer, and it covers only
/// the share of the bounds where it is not yet clear.
pub fn scrim(frame: &mut canvas::Frame<Renderer>, bounds: Rectangle) {
    ramp::fill(
        frame,
        area(bounds.x, bounds.y, bounds.width * CLEARS_AT, bounds.height),
        Axis::Across,
        &[
            (0.0, look::shade()),
            (HOLDS_TO, look::shade()),
            (1.0, look::CLEAR),
        ],
    );
}

// The middle layer: one panel of shade that clears toward the right, so
// every line of the page reads over the art whatever the art holds, and
// the ground under the page's own art where the page has one. The ground
// and its fade are ramps like the scrim, because the renderer draws the
// images of a layer in the order the canvas drew them, and a mesh under
// them all would put the ground under the scrim.
struct Scrim<G> {
    ground: G,
}

impl<G: Fn(Rectangle) -> Ground> canvas::Program<Infallible, Theme, Renderer> for Scrim<G> {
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
        scrim(&mut frame, bounds);
        let laid = (self.ground)(bounds);
        if let (Some(fade), Some(ground)) = (laid.fade(bounds), laid.of(bounds)) {
            ramp::fill(
                &mut frame,
                fade,
                Axis::Down,
                &[(0.0, look::CLEAR), (1.0, look::ground())],
            );
            ramp::fill(
                &mut frame,
                ground,
                Axis::Down,
                &[(0.0, look::ground()), (1.0, look::ground())],
            );
        }
        vec![frame.into_geometry()]
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn bounds() -> Rectangle {
        area(0.0, 0.0, 1920.0, 1080.0)
    }

    // The prefetch asks for a backdrop at the window's logical size, which
    // the harness rounds. A page that asked at another size would decode
    // the backdrop twice and open on black.
    #[test]
    fn a_page_asks_for_the_backdrop_the_prefetch_asked_for() {
        for (size, height) in [
            ((1366.0, 768.0), 768.0),
            ((1280.0, 720.0), 720.0),
            ((1360.0, 768.0), 768.0),
            ((1920.0, 1080.0), 1080.0),
        ] {
            let scale = height / 1080.0;
            let bounds = area(0.0, 0.0, size.0 / scale, size.1 / scale);
            let (width, height) = decode(bounds);
            assert_eq!(height, 1080, "{size:?}");
            assert_eq!((width as f32 * scale).round(), size.0, "{size:?}");
        }
    }

    #[test]
    fn a_page_with_no_ground_lays_none() {
        assert_eq!(Ground::None.of(bounds()), None);
        assert_eq!(Ground::None.fade(bounds()), None);
    }

    #[test]
    fn a_ground_runs_from_its_top_to_the_foot_of_the_frame() {
        let ground = Ground::Below(378.0).of(bounds()).unwrap();
        assert_eq!(ground.y, 378.0);
        assert_eq!(ground.width, 1920.0);
        assert_eq!(ground.y + ground.height, 1080.0);
    }

    #[test]
    fn a_ground_fades_in_just_above_its_top() {
        let fade = Ground::Below(378.0).fade(bounds()).unwrap();
        assert_eq!(fade.y + fade.height, 378.0);
        assert_eq!(fade.height, FADE);
    }

    #[test]
    fn a_ground_below_the_frame_covers_nothing() {
        let ground = Ground::Below(4000.0).of(bounds()).unwrap();
        assert_eq!(ground.height, 0.0);
    }
}
