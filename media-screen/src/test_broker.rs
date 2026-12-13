use std::net::{TcpListener, TcpStream};
use std::time::Duration;

use rustix::event::{PollFd, PollFlags, poll};

/// Bound both parts of the exchange. A reader that never connects would
/// otherwise leave the broker blocked before the first read deadline.
pub(crate) fn accept(listener: &TcpListener) -> TcpStream {
    let limit = Duration::from_secs(5);
    listener.set_nonblocking(true).unwrap();
    let mut ready = [PollFd::new(listener, PollFlags::IN)];
    assert_eq!(
        poll(&mut ready, Some(&limit.try_into().unwrap())).unwrap(),
        1,
        "the reader never connected"
    );
    let (stream, _) = listener.accept().expect("accepting the reader");
    stream.set_nonblocking(false).unwrap();
    stream.set_read_timeout(Some(limit)).unwrap();
    stream.set_write_timeout(Some(limit)).unwrap();
    stream
}
