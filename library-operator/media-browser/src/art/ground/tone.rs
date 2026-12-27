// The color maths of a composed page. A mix runs in OKLab, where a step of
// the same size looks the same at every lightness, so a fade has no grey or
// dark band in the middle.

use std::sync::LazyLock;

/// Linear light, one value each for red, green, and blue, from 0 to 1.
pub(super) type Light = [f32; 3];
/// The cube roots of the cone responses. OKLab is a linear map of these, so
/// a mix of two of them is the same mix of their OKLab values and costs one
/// matrix less each way.
pub(super) type Roots = [f32; 3];
/// `OKLab`: the lightness, then the two color axes.
pub(super) type Lab = [f32; 3];

const STEPS: usize = 4096;

// The two maps of OKLab between linear light and the cone responses.
const TO_CONES: [[f32; 3]; 3] = [
    [0.412_221_46, 0.536_332_55, 0.051_445_995],
    [0.211_903_5, 0.680_699_5, 0.107_396_96],
    [0.088_302_46, 0.281_718_85, 0.629_978_7],
];
const FROM_CONES: [[f32; 3]; 3] = [
    [4.076_741_7, -3.307_711_6, 0.230_969_94],
    [-1.268_438, 2.609_757_4, -0.341_319_4],
    [-0.004_196_086_3, -0.703_418_6, 1.707_614_7],
];

static LINEAR: LazyLock<[f32; 256]> =
    LazyLock::new(|| std::array::from_fn(|code| decoded(code as f32 / 255.0)));

// One entry more than the steps, so the last step has an end to read.
static CODES: LazyLock<Vec<f32>> = LazyLock::new(|| {
    (0..=STEPS + 1)
        .map(|step| encoded((step as f32 / STEPS as f32).min(1.0)) * 255.0)
        .collect()
});

pub(super) fn decoded(value: f32) -> f32 {
    match value <= 0.04045 {
        true => value / 12.92,
        false => ((value + 0.055) / 1.055).powf(2.4),
    }
}

fn encoded(light: f32) -> f32 {
    match light <= 0.003_130_8 {
        true => light * 12.92,
        false => 1.055 * light.powf(1.0 / 2.4) - 0.055,
    }
}

/// The linear light of every 8-bit code.
pub(super) fn linear() -> &'static [f32; 256] {
    &LINEAR
}

/// Linear light to a fractional 8-bit code, from a table, because the power
/// function costs more than the rest of a pixel.
#[derive(Clone, Copy)]
pub(super) struct Codes(&'static [f32]);

impl Codes {
    pub(super) fn new() -> Self {
        Self(&CODES)
    }

    #[inline]
    pub(super) fn of(self, light: f32) -> f32 {
        let at = light.clamp(0.0, 1.0) * STEPS as f32;
        let step = at as usize;
        let (low, high) = (self.0[step], self.0[step + 1]);
        low + (high - low) * (at - step as f32)
    }
}

// A cube root from the exponent bits and one step of Halley's method. It is
// right to about one part in 40,000, far under one 8-bit code. The floor is
// far under one code too. Without it the cubes of black are denormal numbers,
// which take a processor many times as long, and black art is common.
#[inline]
fn cube_root(value: f32) -> f32 {
    let value = value.max(1e-12);
    let guess = f32::from_bits(value.to_bits() / 3 + 709_921_077);
    let cubed = guess * guess * guess;
    guess * (cubed + 2.0 * value) / (2.0 * cubed + value)
}

#[inline]
fn times(matrix: &[[f32; 3]; 3], value: [f32; 3]) -> [f32; 3] {
    matrix.map(|row| row[0] * value[0] + row[1] * value[1] + row[2] * value[2])
}

#[inline]
pub(super) fn roots(light: Light) -> Roots {
    times(&TO_CONES, light).map(cube_root)
}

#[inline]
pub(super) fn light(roots: Roots) -> Light {
    times(&FROM_CONES, roots.map(|root| root * root * root))
}

pub(super) fn lab(roots: Roots) -> Lab {
    times(
        &[
            [0.210_454_26, 0.793_617_8, -0.004_072_047],
            [1.977_998_5, -2.428_592_2, 0.450_593_7],
            [0.025_904_037, 0.782_771_77, -0.808_675_77],
        ],
        roots,
    )
}

pub(super) fn from_lab(lab: Lab) -> Roots {
    times(
        &[
            [1.0, 0.396_337_78, 0.215_803_76],
            [1.0, -0.105_561_346, -0.063_854_17],
            [1.0, -0.089_484_18, -1.291_485_5],
        ],
        lab,
    )
}

#[inline]
fn shows(light: Light) -> bool {
    light.iter().all(|part| (-0.001..1.001).contains(part))
}

/// The light of these roots, with less chroma where the panel cannot show
/// them. The hue and the lightness stay, so a strong color turns paler and
/// never turns to another color.
#[inline]
pub(super) fn shown(roots: Roots) -> Light {
    let direct = light(roots);
    match shows(direct) {
        true => direct,
        false => paler(roots),
    }
}

// Each step halves what is left of the range. Ten steps end under a quarter
// of an 8-bit code, so a page of a strong color has no steps in it. The roots
// of the grey of one lightness are all that lightness, so less chroma is a
// move of the roots toward it, and no step needs the OKLab values.
#[cold]
fn paler(roots: Roots) -> Light {
    let [grey, ..] = lab(roots);
    let at = |share: f32| light(roots.map(|root| grey + (root - grey) * share));
    let (mut low, mut high) = (0.0, 1.0);
    for _ in 0..10 {
        let middle = (low + high) / 2.0;
        match shows(at(middle)) {
            true => low = middle,
            false => high = middle,
        }
    }
    at(low)
}

/// How many pixels one mix takes at once. The compiler turns each loop over
/// this many values into vector instructions, which halves the time of a
/// page.
pub(super) const LANES: usize = 8;

/// Mix this many colors of the art into one page color, each by its own
/// share, and answer the light a panel can show.
#[inline]
pub(super) fn mixed(art: &[Light; LANES], shares: &[f32; LANES], page: Roots) -> [Light; LANES] {
    let mut cones = [[0.0; LANES]; 3];
    for (cone, (row, page)) in cones.iter_mut().zip(TO_CONES.iter().zip(page)) {
        for lane in 0..LANES {
            let [red, green, blue] = art[lane];
            let root = cube_root(row[0] * red + row[1] * green + row[2] * blue);
            cone[lane] = page + (root - page) * shares[lane];
        }
    }
    let mut lights = [[0.0; LANES]; 3];
    for (light, row) in lights.iter_mut().zip(&FROM_CONES) {
        for lane in 0..LANES {
            let cubed = cones.map(|cone| cone[lane] * cone[lane] * cone[lane]);
            light[lane] = row[0] * cubed[0] + row[1] * cubed[1] + row[2] * cubed[2];
        }
    }
    std::array::from_fn(|lane| {
        let direct = lights.map(|light| light[lane]);
        match shows(direct) {
            true => direct,
            false => paler(cones.map(|cone| cone[lane])),
        }
    })
}

/// The relative luminance the contrast ratio is stated in.
pub(super) fn luminance(light: Light) -> f32 {
    0.2126 * light[0] + 0.7152 * light[1] + 0.0722 * light[2]
}
