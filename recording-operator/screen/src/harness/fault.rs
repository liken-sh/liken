//! Breaks the frame loop on purpose (`--fault`), so a test can see what the
//! program does when the GPU or its driver fails. It is only in builds with
//! the `capture` feature, and the image has none of it.

use iced_wgpu::wgpu;

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Kind {
    /// The GPU device is gone, and no more frames can be drawn.
    Lost,
    /// A call into the driver never returns.
    Hung,
}

/// A fault, and the second of the run at which it happens.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Fault {
    pub kind: Kind,
    pub at: f64,
}

impl Fault {
    /// Reads `lost:SECONDS` or `hung:SECONDS`.
    pub fn parse(text: &str) -> Result<Self, String> {
        let read = || {
            let (kind, at) = text.split_once(':')?;
            let kind = match kind {
                "lost" => Kind::Lost,
                "hung" => Kind::Hung,
                _ => return None,
            };
            Some(Self {
                kind,
                at: at.parse().ok()?,
            })
        };
        read().ok_or_else(|| format!("fault {text:?} is not lost:SECONDS or hung:SECONDS"))
    }

    pub fn strike(self, device: &wgpu::Device) {
        eprintln!("studio-screen: the fault {self:?} happens now");
        match self.kind {
            Kind::Lost => device.destroy(),
            Kind::Hung => loop {
                std::thread::park();
            },
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_fault_has_a_kind_and_a_second() {
        let lost = Fault {
            kind: Kind::Lost,
            at: 2.5,
        };
        assert_eq!(Fault::parse("lost:2.5"), Ok(lost));
        assert_eq!(
            Fault::parse("hung:3").map(|fault| fault.kind),
            Ok(Kind::Hung)
        );
        for wrong in ["lost", "tired:3", "hung:soon"] {
            assert!(Fault::parse(wrong).is_err(), "{wrong}");
        }
    }
}
