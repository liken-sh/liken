//! The codes of an input device: a number for each key and for each axis.

/// What a set of codes is about. The numbers are the kernel's.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u16)]
pub enum Kind {
    /// The types of events themselves. In a mask, they say which types come at all.
    Types = 0,
    /// Keys and buttons, `EV_KEY`.
    Keys = 1,
    /// Sticks and hats, `EV_ABS`.
    Axes = 3,
}

impl Kind {
    /// The number of a record of this type.
    #[must_use]
    pub const fn number(self) -> u16 {
        self as u16
    }

    /// The bytes that hold a bit for each code. `KEY_MAX` is 0x2ff and `ABS_MAX` is 0x3f. The
    /// kernel has 32 types, and a mask has to be a whole number of words.
    pub(crate) const fn size(self) -> usize {
        match self {
            Kind::Keys => KEY_BYTES,
            Kind::Types | Kind::Axes => 8,
        }
    }
}

pub(crate) const KEY_BYTES: usize = 96;

/// A set of codes, as the kernel writes it: a bit for each code, the lowest bit of a byte first.
#[derive(Clone, PartialEq, Eq)]
pub struct Codes(pub(crate) [u8; KEY_BYTES]);

impl Codes {
    #[must_use]
    pub fn has(&self, code: u16) -> bool {
        let byte = self.0.get(usize::from(code / 8));
        byte.is_some_and(|byte| byte >> (code % 8) & 1 == 1)
    }

    /// The codes in order.
    pub fn iter(&self) -> impl Iterator<Item = u16> {
        let codes = (0..).zip(&self.0);
        codes.flat_map(|(at, byte)| {
            let bits = (0..8).filter(move |bit| byte >> bit & 1 == 1);
            bits.map(move |bit| at * 8 + bit)
        })
    }
}

/// A code that the kernel doesn't have is left out.
impl FromIterator<u16> for Codes {
    fn from_iter<Items: IntoIterator<Item = u16>>(codes: Items) -> Self {
        let mut bits = [0; KEY_BYTES];
        for code in codes {
            if let Some(byte) = bits.get_mut(usize::from(code / 8)) {
                *byte |= 1 << (code % 8);
            }
        }
        Self(bits)
    }
}

impl std::fmt::Debug for Codes {
    fn fmt(&self, to: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        to.debug_set().entries(self.iter()).finish()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_set_has_each_code_once_and_in_order() {
        let codes: Codes = [0x2ff, 17, 0, 17, 8, 0x300, u16::MAX].into_iter().collect();
        assert_eq!(codes.iter().collect::<Vec<_>>(), [0, 8, 17, 0x2ff]);
        assert_eq!(format!("{codes:?}"), "{0, 8, 17, 767}");
        assert_eq!(codes.0[..3], [1, 1, 2]);
        let has = [17, 16, 0x2ff, 0x300, u16::MAX].map(|code| codes.has(code));
        assert_eq!(has, [true, false, true, false, false]);
    }
}
