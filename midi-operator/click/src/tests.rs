//! Plays the scripts of testdata/recordings.txt on a fake clock. The file also has what
//! the Go program that the click replaced did with each of them, to the nanosecond.

use clock::pipes::limited;
use clock::room::{Recording, Room, Script};
use clock::{Event, Inputs, Output, Time};

use super::*;

/// Plays a script, as `Cables` in main.rs plays the devices.
fn story(case: &Recording) -> String {
    let mut room = Room::new(Script::read(&case.script));
    let mut click = Click::new(case.channel(10));
    let mut played = Ok(());
    while played.is_ok() && !room.ended() {
        let deadline = click
            .patience()
            .map(|patience| room.now() + patience.as_nanos() as Time);
        let mut bytes = [0; 256];
        match room.wait(deadline, &mut bytes) {
            Ok(Event::Clock(length)) => {
                bytes[..length].iter().for_each(|&byte| click.receive(byte))
            }
            Ok(Event::Deadline) => click.nothing_came(),
            Ok(_) => {}
            Err(error) => played = Err(error),
        }
        played = played.and(send(&mut room, &mut click));
    }
    click.stop();
    let ended = send(&mut room, &mut click);
    room.story(&played.and(ended), &[])
}

fn send(room: &mut Room, click: &mut Click) -> Result<(), String> {
    let written: Vec<_> = click
        .messages
        .drain(..)
        .map(|message| room.write(&message))
        .collect();
    written
        .into_iter()
        .collect::<Result<(), _>>()
        .map_err(|error| format!("sending a note to the output: {error}"))
}

#[test]
fn each_recording_plays_the_same() {
    let all = Recording::read_all(include_str!("../testdata/recordings.txt"));
    assert!(all.len() > 20);
    for case in all {
        assert_eq!(story(&case), case.story, "{}", case.name);
    }
}

/// The machine stood still, and the silence is over before the click could read the ticks
/// that waited.
#[test]
fn ticks_that_waited_through_a_stall_still_count() {
    let mut click = Click::new(10);
    let count_in = [0xF0, 0x7F, 0x7F, 3, 1, 0, 0, 0xF7, 0xF8];
    count_in.iter().for_each(|&byte| click.receive(byte));
    click.nothing_came();
    (0..24).for_each(|_| click.receive(0xF8));
    let want = [[0x99, 0x4C, 0x70], [0x89, 0x4C, 0], [0x99, 0x4D, 0x58]];
    assert_eq!(click.messages, want);
}

/// A device that takes so many bytes in each write.
struct Takes(usize, Vec<u8>, UnixStream);

impl Write for Takes {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        let count = bytes.len().min(self.0);
        self.1.extend(&bytes[..count]);
        Ok(count)
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

impl AsFd for Takes {
    fn as_fd(&self) -> std::os::fd::BorrowedFd<'_> {
        self.2.as_fd()
    }
}

/// Sends a note to such a device, and returns what it got.
fn sent(takes: usize) -> (Result<(), String>, Vec<u8>) {
    let (ending, device) = UnixStream::pair().unwrap();
    let mut cables = Cables {
        clock: File::open("/dev/null").unwrap(),
        out: Takes(takes, Vec::new(), device),
        ending,
        limit: None,
    };
    let mut click = Click::new(10);
    click.messages.push([0x99, 0x4C, 0x70]);
    limited(move || (cables.send(&mut click), cables.out.1))
}

#[test]
fn a_device_that_takes_a_part_of_a_note_gets_the_rest() {
    assert_eq!(sent(2), (Ok(()), vec![0x99, 0x4C, 0x70]));
}

#[test]
fn a_device_that_takes_nothing_ends_the_click() {
    let error = "sending a note to the output: it takes nothing";
    assert_eq!(sent(0), (Err(error.into()), vec![]));
}
