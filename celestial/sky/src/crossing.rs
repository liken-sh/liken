//! The second at which something in the sky crosses a limit.

use crate::sky::Failure;

/// The first whole second after `from`, up to `to`, at which `holds` gives
/// `after`. The caller knows that it gives the opposite at `from` and
/// `after` at `to`, and that it changes once between them.
pub fn between(
    mut from: i64,
    mut to: i64,
    after: bool,
    holds: impl Fn(i64) -> Result<bool, Failure>,
) -> Result<i64, Failure> {
    while to - from > 1 {
        let middle = from + (to - from) / 2;
        if holds(middle)? == after {
            to = middle;
        } else {
            from = middle;
        }
    }
    Ok(to)
}

/// When something is above a limit over a span.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Passage {
    /// Whether it is above the limit at the start of the span.
    pub above: bool,
    /// The first second at which it is above the limit and was not before.
    pub rises: Option<i64>,
    /// The first second at which it is no longer above the limit.
    pub sets: Option<i64>,
}

/// Finds the first rise and the first set from one look to the next. A
/// passage above or below the limit that is shorter than the time between
/// two looks can go unseen.
pub fn passage(
    looks: impl IntoIterator<Item = i64>,
    above: impl Fn(i64) -> Result<bool, Failure>,
) -> Result<Passage, Failure> {
    let mut looks = looks.into_iter();
    let mut passage = Passage {
        above: false,
        rises: None,
        sets: None,
    };
    let Some(mut before) = looks.next() else {
        return Ok(passage);
    };
    let mut was = above(before)?;
    passage.above = was;
    for look in looks {
        let is = above(look)?;
        if is != was {
            let crossing = if is {
                &mut passage.rises
            } else {
                &mut passage.sets
            };
            if crossing.is_none() {
                *crossing = Some(between(before, look, is, &above)?);
            }
            if passage.rises.is_some() && passage.sets.is_some() {
                break;
            }
        }
        (before, was) = (look, is);
    }
    Ok(passage)
}

/// The seconds from `from` to `to` in steps, with `to` at the end.
pub fn looks(from: i64, to: i64, step: usize) -> impl Iterator<Item = i64> {
    (from..to).step_by(step).chain(std::iter::once(to))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_passage_has_the_first_rise_and_the_first_set() {
        let up = |ranges: &'static [(i64, i64)]| {
            move |at: i64| Ok(ranges.iter().any(|(from, to)| (*from..*to).contains(&at)))
        };
        let passage = |ranges| super::passage(looks(0, 1000, 60), up(ranges)).unwrap();
        let want = |above, rises, sets| Passage { above, rises, sets };
        assert_eq!(passage(&[]), want(false, None, None));
        assert_eq!(passage(&[(0, 2000)]), want(true, None, None));
        assert_eq!(passage(&[(0, 137)]), want(true, None, Some(137)));
        assert_eq!(passage(&[(137, 2000)]), want(false, Some(137), None));
        assert_eq!(
            passage(&[(0, 90), (400, 990)]),
            want(true, Some(400), Some(90))
        );
        assert_eq!(passage(&[(1000, 1001)]), want(false, Some(1000), None));
    }
}
