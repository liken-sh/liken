// The page color, from the art's own left edge. The page is light where that
// edge is light and dark where it is dark, and it keeps a little of the
// edge's change from top to bottom, so the art looks as if it carries on.

use image::RgbImage;

use super::PageColor;
use super::scale::{Part, Rows};
use super::tone::{self, Codes, Lab};

// The edge is the left 6 of 96 columns of the art, in 54 rows.
const ROWS: usize = 54;
const COLUMNS: usize = 6;
const OF: f32 = 96.0;

// The spread of the blur down the edge, in those rows.
const SPREAD: f32 = 14.0;

// An edge lighter than this makes a light page.
const LIGHT: f32 = 0.60;

// The most chroma a page color has, so a vivid edge does not glare.
const CHROMA: f32 = 0.16;

/// The colors of a page from top to bottom.
pub(super) struct Field {
    rows: [Lab; ROWS],
}

impl Field {
    pub(super) fn of(art: &RgbImage) -> Self {
        let edge = edge(art);
        let middle = median(edge.map(|lab| lab[0]));
        let pale = middle > LIGHT;
        let rows = blurred(&edge).map(|lab| {
            let drift = (lab[0] - middle) * 0.15;
            let lightness = match pale {
                true => (middle.max(0.82) + drift).max(0.80),
                false => (middle.min(0.30) + drift).clamp(0.0, 0.32),
            };
            colored(lab, lightness)
        });
        Self { rows }
    }

    /// The color at this share of the way down the page.
    pub(super) fn at(&self, share: f32) -> Lab {
        let at = (share * ROWS as f32 - 0.5).clamp(0.0, (ROWS - 1) as f32);
        let row = (at as usize).min(ROWS - 2);
        let (from, to) = (self.rows[row], self.rows[row + 1]);
        std::array::from_fn(|part| from[part] + (to[part] - from[part]) * (at - row as f32))
    }

    /// The color of the page, as a screen reads it back from the pixels.
    pub(super) fn color(&self) -> PageColor {
        let [top, foot] = [0.0, 1.0].map(|share| {
            let light = tone::shown(tone::from_lab(self.at(share)));
            light.map(|part| Codes::new().of(part) / 255.0)
        });
        let mean = std::array::from_fn(|part| {
            self.rows.iter().map(|row| row[part]).sum::<f32>() / ROWS as f32
        });
        PageColor::of(top, foot, mean)
    }

    /// The luminance of the page's middle color.
    pub(super) fn luminance(&self) -> f32 {
        median(
            self.rows
                .map(|lab| tone::luminance(tone::shown(tone::from_lab(lab)))),
        )
    }
}

// The edge's own hue at this lightness. A darker page takes less chroma in
// proportion, because the same chroma on a darker color looks stronger.
fn colored([edge, a, b]: Lab, lightness: f32) -> Lab {
    let share = (lightness / edge.max(0.05)).min(1.0);
    let chroma = a.hypot(b) * share;
    let share = share * (CHROMA / chroma.max(1e-4)).min(1.0);
    [lightness, a * share, b * share]
}

// The middle color of each row of the edge, so one bright thing at the edge
// does not color the page.
fn edge(art: &RgbImage) -> [Lab; ROWS] {
    let whole = Part::centered(art, 16.0 / 9.0);
    let part = Part {
        width: whole.width * COLUMNS as f32 / OF,
        ..whole
    };
    let mut rows = Rows::new(art, part, COLUMNS, ROWS);
    std::array::from_fn(|at| {
        let row = rows.row(at).as_chunks::<3>().0;
        let colors: [Lab; COLUMNS] =
            std::array::from_fn(|column| tone::lab(tone::roots(row[column])));
        std::array::from_fn(|part| median(colors.map(|lab| lab[part])))
    })
}

// Every count here is even, so the median is the mean of the middle two.
fn median<const N: usize>(mut values: [f32; N]) -> f32 {
    values.sort_by(f32::total_cmp);
    (values[N / 2 - 1] + values[N / 2]) / 2.0
}

// The end rows stand for the rows past them.
fn blurred(edge: &[Lab; ROWS]) -> [Lab; ROWS] {
    let reach = (SPREAD * 4.0) as i64;
    let share = |away: i64| (-(away as f32 / SPREAD).powi(2) / 2.0).exp();
    let whole: f32 = (-reach..=reach).map(share).sum();
    std::array::from_fn(|at| {
        let mut sum = [0.0; 3];
        for away in -reach..=reach {
            let row = edge[(at as i64 + away).clamp(0, ROWS as i64 - 1) as usize];
            for (sum, part) in sum.iter_mut().zip(row) {
                *sum += part * share(away) / whole;
            }
        }
        sum
    })
}
