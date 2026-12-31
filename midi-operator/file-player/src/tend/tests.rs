use super::*;

/// The operator says the number of the file again in each bar, and one of them has room.
#[test]
fn a_number_that_did_not_fit_is_asked_for_again() {
    let (asks, mut asked) = UnixStream::pair().unwrap();
    asks.set_nonblocking(true).unwrap();
    asked.set_nonblocking(true).unwrap();
    while (&asks).write(&[1; 256]).is_ok() {}
    let songs = FromShelf {
        ready: channel().1,
        last: RefCell::new(None),
        wanted: Cell::new(0),
        asks,
    };
    songs.choose(5);
    let mut numbers = Vec::new();
    let _ = asked.read_to_end(&mut numbers);
    assert!(!numbers.contains(&5));
    songs.choose(5);
    songs.choose(5);
    numbers.clear();
    let _ = asked.read_to_end(&mut numbers);
    assert_eq!(numbers, [5]);
}
