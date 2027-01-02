//! The order of names with numbers in them, so that track 2 comes before track 10. Names
//! often have no zeros in front, and the order of bytes would put 10 first.

use std::cmp::Ordering;

/// Compares two names run by run: a run of digits by its value, and any other run by its
/// bytes.
pub fn compare(mut a: &[u8], mut b: &[u8]) -> Ordering {
    while let (Some(first), Some(second)) = (a.first(), b.first()) {
        let digits = first.is_ascii_digit();
        if digits != second.is_ascii_digit() {
            return first.cmp(second);
        }
        let (left, rest) = run(a, digits);
        a = rest;
        let (right, rest) = run(b, digits);
        b = rest;
        let order = if digits {
            numbers(left, right)
        } else {
            left.cmp(right)
        };
        if order.is_ne() {
            return order;
        }
    }
    a.len().cmp(&b.len())
}

/// The bytes at the start that are digits, or that are none, and the rest of the name.
fn run(name: &[u8], digits: bool) -> (&[u8], &[u8]) {
    let end = name
        .iter()
        .position(|byte| byte.is_ascii_digit() != digits)
        .unwrap_or(name.len());
    name.split_at(end)
}

/// Compares two numbers of any length. Of two equal values, the one with fewer zeros in front
/// comes first, so that names that differ only in those zeros have an order too.
fn numbers(a: &[u8], b: &[u8]) -> Ordering {
    let (left, right) = (value(a), value(b));
    left.len()
        .cmp(&right.len())
        .then_with(|| left.cmp(right))
        .then_with(|| a.len().cmp(&b.len()))
}

fn value(digits: &[u8]) -> &[u8] {
    let zeros = digits.iter().take_while(|&&digit| digit == b'0').count();
    &digits[zeros..]
}
