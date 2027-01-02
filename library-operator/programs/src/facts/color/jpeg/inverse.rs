//! The inverse discrete cosine transform of one block, in the arithmetic of Go's `image/jpeg`.
//!
//! The standard leaves the rounding to each decoder, and the color of a film is in the catalog and
//! in ledgers as counts that depend on it. This is the transform of Loeffler, Ligtenberg, and
//! Moschytz with the constants, the shifts, and so the last bit of `image/jpeg/dct.go`, which is
//! Copyright 2025 The Go Authors under the license in `LICENSE-go`. That file explains the
//! precision of each step.

use std::num::Wrapping;

/// The 64 values of a block, row after row.
pub type Block = [Wrapping<i32>; 64];

pub const EMPTY: Block = [Wrapping(0); 64];

type Fixed = Wrapping<i32>;

// Each constant has 60 bits after the point.
const COS_1: u64 = 1_130_768_441_178_740_757;
const SIN_1: u64 = 224_923_827_593_068_887;
const COS_3: u64 = 958_619_196_450_722_178;
const SIN_3: u64 = 640_528_868_967_736_374;
const HALF_ROOT: u64 = 815_238_614_083_298_888;
const HALF_ROOT_COS_6: u64 = 311_978_311_033_955_632;
const HALF_ROOT_SIN_6: u64 = 753_182_269_664_427_492;

/// A constant rounded to so many bits after the point.
const fn fixed(constant: u64, bits: u32) -> Fixed {
    Wrapping(((constant + (1 << (59 - bits))) >> (60 - bits)) as i32)
}

const fn negative(value: Fixed) -> Fixed {
    Wrapping(-value.0)
}

fn butterfly(one: Fixed, other: Fixed) -> (Fixed, Fixed) {
    (one + other, one - other)
}

/// A rotation and a scaling in three multiplications.
fn turned(one: Fixed, other: Fixed, cos: Fixed, sin: Fixed) -> (Fixed, Fixed) {
    let sum = cos * (one + other);
    (sum + (sin - cos) * other, sum - (cos + sin) * one)
}

/// Transforms a block of coefficients in place into samples around 0.
pub fn transform(block: &mut Block) {
    for row in 0..8 {
        let at = |column: usize| row * 8 + column;
        let line = of_a_row(std::array::from_fn(|column| block[at(column)]));
        for (column, value) in line.into_iter().enumerate() {
            block[at(column)] = value;
        }
    }
    for column in 0..8 {
        let at = |row: usize| row * 8 + column;
        let line = of_a_column(std::array::from_fn(|row| block[at(row)]));
        for (row, value) in line.into_iter().enumerate() {
            block[at(row)] = value;
        }
    }
}

fn of_a_row([x0, x7, x2, x5, x1, x6, x3, x4]: [Fixed; 8]) -> [Fixed; 8] {
    let (x0, x1) = butterfly(x0 << 17, x1 << 17);
    let (x2, x3) = turned(
        x2,
        x3,
        const { fixed(HALF_ROOT_COS_6, 18) },
        const { negative(fixed(HALF_ROOT_SIN_6, 18)) },
    );
    let (x1, x2) = butterfly(x1, x2);
    let (x0, x3) = butterfly(x0, x3);

    let (x7, x4) = butterfly(x7 << 7, x4 << 7);
    let x6 = x6 * const { fixed(HALF_ROOT, 8) };
    let x5 = x5 * const { fixed(HALF_ROOT, 8) };
    let (x7, x5) = butterfly(x7, x5);
    let (x4, x6) = butterfly(x4, x6);
    let (x4, x7) = turned_by_3(x4 >> 2, x7 >> 2);
    let (x5, x6) = turned_by_1(x5 >> 2, x6 >> 2);

    last([x0, x1, x2, x3, x4, x5, x6, x7])
}

fn of_a_column([x0, x7, x2, x5, x1, x6, x3, x4]: [Fixed; 8]) -> [Fixed; 8] {
    // The half that makes the shifts at the end round.
    let (x0, x1) = butterfly(x0 + Wrapping(1 << 19), x1);
    let (x0, x1) = (x0 >> 2, x1 >> 2);
    let (x2, x3) = turned(
        x2 >> 13,
        x3 >> 13,
        const { fixed(HALF_ROOT_COS_6, 12) },
        const { negative(fixed(HALF_ROOT_SIN_6, 12)) },
    );
    let (x1, x2) = butterfly(x1, x2);
    let (x0, x3) = butterfly(x0, x3);

    let (x7, x4) = butterfly(x7, x4);
    let x5 = (x5 >> 13) * const { fixed(HALF_ROOT, 14) };
    let x6 = (x6 >> 13) * const { fixed(HALF_ROOT, 14) };
    let (x7, x5) = butterfly(x7, x5);
    let (x4, x6) = butterfly(x4, x6);
    let (x4, x7) = turned_by_3(x4 >> 14, x7 >> 14);
    let (x5, x6) = turned_by_1(x5 >> 14, x6 >> 14);

    last([x0, x1, x2, x3, x4, x5, x6, x7]).map(|value| value >> 18)
}

fn turned_by_3(one: Fixed, other: Fixed) -> (Fixed, Fixed) {
    turned(
        one,
        other,
        const { fixed(COS_3, 12) },
        const { negative(fixed(SIN_3, 12)) },
    )
}

fn turned_by_1(one: Fixed, other: Fixed) -> (Fixed, Fixed) {
    turned(
        one,
        other,
        const { fixed(COS_1, 12) },
        const { negative(fixed(SIN_1, 12)) },
    )
}

fn last([x0, x1, x2, x3, x4, x5, x6, x7]: [Fixed; 8]) -> [Fixed; 8] {
    [
        x0 + x7,
        x1 + x6,
        x2 + x5,
        x3 + x4,
        x3 - x4,
        x2 - x5,
        x1 - x6,
        x0 - x7,
    ]
}
