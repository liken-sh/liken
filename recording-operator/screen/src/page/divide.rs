//! Divide one panel between the mixer and the instruments.
#[derive(Clone, Copy, Debug)]
pub struct Size {
    pub range: f32,
    pub pedal: bool,
    pub wheel: bool,
    pub drums: bool,
}

#[derive(Clone, Copy, Debug)]
pub struct Plan {
    pub row: f32,
    pub sound: f32,
    pub lanes: u8,
    pub limit: usize,
    minimum: f32,
    step: f32,
}

impl Plan {
    pub fn staff(&self, p: &Size) -> f32 {
        if p.drums {
            self.minimum
        } else {
            self.minimum.max(self.step * p.range)
        }
    }

    fn total(&self, n: usize, blocks: &[&[Size]]) -> f32 {
        let mut height = n as f32 * self.row;
        for parts in blocks {
            height += 46. + self.sound;
            for p in parts.iter().take(self.limit) {
                height += self.staff(p) + 5.;
                if self.lanes > 0 && p.pedal {
                    height += 24.;
                }
                if self.lanes > 1 && p.wheel {
                    height += 24.;
                }
            }
        }
        height
    }
}

pub fn divide(room: usize, n: usize, blocks: &[&[Size]]) -> Plan {
    let sets = [
        (60., 36., 2.5, 2, 80.),
        (48., 36., 2.5, 2, 72.),
        (48., 36., 2., 1, 64.),
        (40., 36., 0., 0, 56.),
        (34., 32., 0., 0, 48.),
        (34., 24., 0., 0, 48.),
    ];
    let many = blocks.iter().any(|p| p.len() > 8);
    let instruments = blocks.len();
    let height = room as f32;
    let mut plans = sets.into_iter().map(|(row, minimum, step, lanes, sound)| {
        let mut plan = Plan {
            row,
            minimum,
            step,
            lanes,
            sound,
            limit: usize::MAX,
        };
        if many {
            plan.minimum = 26.;
            plan.step = 0.;
            plan.lanes = 0;
            plan.sound = sound.min(64.);
        }
        plan
    });
    let mut p = plans
        .find(|p| p.total(n, blocks) <= height)
        .unwrap_or_else(|| {
            let limit =
                (room.saturating_sub(34 * n + 94 * instruments) / 29 / instruments.max(1)).max(1);
            let mut p = Plan {
                row: 34.,
                minimum: if many { 26. } else { 24. },
                step: 0.,
                lanes: 0,
                sound: 48.,
                limit,
            };
            // At the extreme, keep every mixer input and one staff per instrument.
            if p.total(n, blocks) > height {
                p.minimum = 24.;
            }
            if n > 0 {
                p.row = ((height - p.total(0, blocks)) / n as f32).clamp(1., 34.);
            }
            p
        });
    if n > 0 {
        p.row += ((height - p.total(n, blocks)) / n as f32).clamp(0., 64. - p.row);
    }
    for target in [4., 9.] {
        if target == 9. {
            while p.row < 150. {
                let row = p.row + 1.;
                let next = Plan {
                    row,
                    sound: p.sound.max(row.floor()),
                    ..p
                };
                if next.total(n, blocks) > height {
                    break;
                }
                p = next;
            }
        }
        while p.step > 0. && p.step < target {
            let next = Plan {
                step: (p.step * 20.).round() / 20. + 0.05,
                ..p
            };
            if next.total(n, blocks) > height {
                break;
            }
            p = next;
        }
    }
    p.row = p.row.floor();
    p
}

const SPANS: [(f64, f64); 9] = [
    (60., 20.),
    (300., 60.),
    (900., 300.),
    (1800., 600.),
    (3600., 900.),
    (7200., 1800.),
    (14400., 3600.),
    (28800., 7200.),
    (57600., 14400.),
];

pub fn scale(seconds: f64) -> (f64, f64) {
    SPANS
        .into_iter()
        .find(|(span, _)| seconds <= *span)
        .unwrap_or(SPANS[8])
}

#[cfg(test)]
mod tests {
    use super::*;

    fn voices(ranges: &[u32]) -> Vec<Size> {
        ranges
            .iter()
            .enumerate()
            .map(|(i, r)| Size {
                range: *r as f32,
                pedal: i == 0,
                wheel: i == 0,
                drums: *r == 0,
            })
            .collect()
    }

    #[test]
    fn reference_heights() {
        for (n, room, ranges, row, staff, sound) in [
            (6, 800, &[48, 24, 36, 0][..], 51, &[120, 60, 90, 36][..], 72),
            (7, 800, &[42, 18, 24, 0], 52, &[105, 45, 60, 36], 72),
            (6, 800, &[48], 71, &[194], 80),
            (6, 800, &[48; 16], 35, &[26; 16], 48),
            (1, 756, &[42], 150, &[357], 150),
        ] {
            let voices = voices(ranges);
            let plan = divide(room, n, &[&voices]);
            assert_eq!((plan.row as i32, plan.sound as i32), (row, sound));
            assert_eq!(
                voices
                    .iter()
                    .map(|p| plan.staff(p).round() as i32)
                    .collect::<Vec<_>>(),
                staff
            );
        }
    }

    #[test]
    fn lanes_give_way_before_parts() {
        let band = voices(&[48, 24, 36, 0]);
        let plan = |n| divide(800, n, &[&band]);
        assert_eq!(plan(6).lanes, 2);
        assert_eq!(plan(8).lanes, 1);
        assert_eq!(plan(10).lanes, 0);
        assert_eq!(plan(10).limit, usize::MAX);
        let full = voices(&[48; 16]);
        assert_eq!(divide(800, 14, &[&full]).limit, 7);
        assert_eq!(divide(800, 12, &[&full, &full]).limit, 3);
        assert!(divide(756, 32, &[&full]).row > 0.);
    }

    #[test]
    fn the_axis_changes_only_after_the_end_of_a_span() {
        for (i, &(seconds, tick)) in SPANS.iter().enumerate() {
            assert_eq!(scale(seconds), (seconds, tick));
            assert_eq!(scale(seconds + 0.1), SPANS[(i + 1).min(SPANS.len() - 1)]);
        }
    }
}
