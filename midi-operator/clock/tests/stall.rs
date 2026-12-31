//! A machine that stands still while the clock goes on.

use std::cell::RefCell;
use std::rc::Rc;

use clock::{Event, Follower, Inputs, MILLISECOND, Notes, Output, Part, Song, Time};

/// The buffer of the kernel keeps the ticks while the program does something else.
#[derive(Default)]
struct Kernel {
    now: Time,
    arrivals: Vec<(Time, u8)>,
    writes: Vec<Time>,
}

#[derive(Clone)]
struct Devices(Rc<RefCell<Kernel>>);

impl Inputs for Devices {
    fn now(&self) -> Time {
        self.0.borrow().now
    }

    fn ended(&self) -> bool {
        false
    }

    /// As the cable does, it looks at the deadline before it reads the bytes that wait.
    fn wait(&mut self, deadline: Option<Time>, buffer: &mut [u8]) -> Result<Event, String> {
        let kernel = &mut *self.0.borrow_mut();
        let next = kernel.arrivals.first().map(|(at, _)| (*at).max(kernel.now));
        if let Some(deadline) =
            deadline.filter(|at| *at <= kernel.now || next.is_none_or(|next| *at <= next))
        {
            kernel.now = kernel.now.max(deadline);
            return Ok(Event::Deadline);
        }
        let Some(next) = next else {
            return Ok(Event::Ended);
        };
        kernel.now = next;
        let here = kernel
            .arrivals
            .iter()
            .take_while(|(at, _)| *at <= next)
            .count();
        for (to, (_, byte)) in buffer.iter_mut().zip(kernel.arrivals.drain(..here)) {
            *to = byte;
        }
        Ok(Event::Clock(here))
    }
}

/// The second write takes longer than the silence after which a clock is gone.
impl Output for Devices {
    fn write(&mut self, _: &[u8]) -> Result<(), String> {
        let kernel = &mut *self.0.borrow_mut();
        kernel.writes.push(kernel.now / MILLISECOND);
        if kernel.writes.len() == 2 {
            kernel.now += 700 * MILLISECOND;
        }
        Ok(())
    }

    fn farewell(&mut self) {}
}

/// Plays a note on each beat.
struct Beats;

impl Part for Beats {
    fn overdue(&mut self, _: &Song, _: &mut Notes) {}
    fn bar(&mut self, _: &Song, _: &mut Notes) {}
    fn tick(&mut self, song: &Song, notes: &mut Notes) {
        if song.position % 24 == 0 {
            notes.begin(60, 100);
            notes.send();
        }
    }
    fn due(&self, _: &Song) -> Option<Time> {
        None
    }
    fn wake(&mut self, _: &Song, _: &mut Notes) {}
    fn stop(&mut self, _: &Song, _: &mut Notes) {}
    fn program(&mut self, _: usize) {}
    fn quarter_notes_per_minute(&self) -> i64 {
        125
    }
}

/// The program stood still for longer than a sender may, but the sender did not. The
/// ticks that waited still count, so the part goes on at the right place.
#[test]
fn ticks_that_waited_through_a_stall_still_count() {
    let marker = [0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7].map(|byte| (0, byte));
    let ticks = (0..96).map(|tick| (tick * 20 * MILLISECOND, 0xF8));
    let arrivals = marker.into_iter().chain(ticks).collect();
    let mut devices = Devices(Rc::new(RefCell::new(Kernel {
        arrivals,
        ..Kernel::default()
    })));
    let mut follower = Follower::new(Beats, Box::new(devices.clone()), 10);
    assert_eq!(follower.play(&mut devices), Ok(()));
    // The third beat was due at 960 ms, and the stall went on until 1180 ms.
    assert_eq!(devices.0.borrow().writes, [0, 480, 1180, 1440]);
}
