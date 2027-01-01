//! Real descriptors. A pair of sockets stands for a MIDI device here.

use std::io::{self, Read, Write};
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::UnixStream;
use std::thread;
use std::time::Duration;

use clock::allocations::{Counting, allocations};
use clock::pipes::limited;
use clock::{Cable, Ending, Event, Inputs, Output};

const HOUR: i64 = 3_600_000_000_000;

/// Both ends of a cable whose program ends when a byte comes from the last one.
fn cable() -> (Cable<UnixStream>, UnixStream, UnixStream) {
    let (device, far) = UnixStream::pair().unwrap();
    device.set_nonblocking(true).unwrap();
    let (ending, told) = Ending::pair().unwrap();
    (Cable::new(device, "the cable", ending), far, told)
}

#[test]
fn what_ends_a_wait() {
    limited(every_end_of_a_wait);
}

fn every_end_of_a_wait() {
    let (cable, mut clock, mut told) = cable();
    let (keyboard, mut hand) = UnixStream::pair().unwrap();
    let (drums, mut sticks) = UnixStream::pair().unwrap();
    let mut cable = cable
        .with_other("keyboard", keyboard, "the keys")
        .with_other("drums", drums, "the kit");
    let mut bytes = [0; 8];
    let mut wait = |deadline| cable.wait(deadline, &mut bytes);
    assert_eq!(wait(Some(0)), Ok(Event::Deadline));
    clock.write_all(&[0xF8, 0xF8]).unwrap();
    assert_eq!(
        wait(Some(0)),
        Ok(Event::Deadline),
        "the deadline comes before the clock"
    );
    assert_eq!(wait(Some(HOUR)), Ok(Event::Clock(2)));
    hand.write_all(&[0x90, 60, 100]).unwrap();
    clock.write_all(&[0xF8]).unwrap();
    assert_eq!(wait(None), Ok(Event::Other("keyboard", 3)));
    sticks.write_all(&[0x99, 36]).unwrap();
    assert_eq!(wait(None), Ok(Event::Other("drums", 2)));
    assert_eq!(wait(None), Ok(Event::Clock(1)));
    assert_eq!(wait(Some(0)), Ok(Event::Deadline), "nobody plays");
    drop(hand);
    assert_eq!(wait(None), Err("reading the keyboard: EOF".into()));
    told.write_all(&[0]).unwrap();
    assert_eq!(wait(None), Ok(Event::Ended));
    assert!(cable.ended());
}

#[global_allocator]
static COUNTING: Counting = Counting;

/// A tick is late when its wait allocates.
#[test]
fn a_wait_allocates_nothing() {
    let (cable, mut clock, _told) = cable();
    let (keyboard, mut hand) = UnixStream::pair().unwrap();
    let mut cable = cable.with_other("keyboard", keyboard, "the keys");
    let mut bytes = [0; 8];
    clock.write_all(&[0xF8]).unwrap();
    hand.write_all(&[0x90, 60, 100]).unwrap();
    let count = allocations(|| {
        assert_eq!(
            cable.wait(None, &mut bytes),
            Ok(Event::Other("keyboard", 3))
        );
        assert_eq!(cable.wait(Some(HOUR), &mut bytes), Ok(Event::Clock(1)));
        assert_eq!(cable.write(&[0x90, 60, 100]), Ok(()));
    });
    assert_eq!(count, 0);
}

#[test]
fn a_cable_that_is_pulled() {
    let (mut cable, clock, _told) = cable();
    drop(clock);
    assert_eq!(
        cable.wait(None, &mut [0; 8]),
        Err("reading the clock: EOF".into())
    );
    assert_eq!(
        cable.write(&[0xF8]),
        Err("write the cable: broken pipe".into())
    );
}

/// A write waits for a device that is full, and goes on when it takes more.
#[test]
fn a_write_that_waits() {
    const SIZE: usize = 1 << 20;
    let (mut cable, mut synthesizer, _told) = cable();
    let limit = Some(Duration::from_secs(20));
    synthesizer.set_read_timeout(limit).unwrap();
    let writing = thread::spawn(move || cable.write(&[0xF8; SIZE]));
    synthesizer.read_exact(&mut vec![0; SIZE]).unwrap();
    assert_eq!(writing.join().unwrap(), Ok(()));
}

/// A device that is full doesn't hold up the end of the program.
#[test]
fn a_write_gives_up_when_the_program_has_to_end() {
    let (mut cable, _synthesizer, mut told) = cable();
    told.write_all(&[0]).unwrap();
    let write = move || {
        let message = vec![0xF8; 1 << 20];
        let first = cable.write(&message);
        cable.farewell();
        (first, cable.write(&message))
    };
    let gave_up = Err("write the cable: i/o timeout".to_owned());
    assert_eq!(limited(write), (gave_up.clone(), gave_up));
}

/// A device that takes no byte, and says no reason.
struct Closed(UnixStream);

impl Write for &Closed {
    fn write(&mut self, _: &[u8]) -> io::Result<usize> {
        Ok(0)
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

impl AsFd for Closed {
    fn as_fd(&self) -> BorrowedFd<'_> {
        self.0.as_fd()
    }
}

#[test]
fn a_device_that_takes_nothing() {
    let (ending, told) = Ending::pair().unwrap();
    let mut cable = Cable::new(Closed(told), "the cable", ending);
    let written = limited(move || cable.write(&[0xF8]));
    assert_eq!(written, Err("write the cable: unexpected EOF".into()));
}

#[test]
fn the_end_of_a_program_cuts_a_wait() {
    let (ending, mut told) = Ending::pair().unwrap();
    assert!(!ending.wait(Duration::ZERO));
    told.write_all(&[0]).unwrap();
    assert!(ending.try_clone().unwrap().wait(Duration::from_secs(3600)));
}
