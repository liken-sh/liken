//! The end of the program, for a wait of the runtime.

use std::os::fd::AsFd;
use std::os::unix::net;

use tokio::net::UnixStream;

use crate::ending::Ending;

/// Returns a future that is done once the end has come. It must run in the runtime.
pub fn of(ending: &Ending) -> Result<impl Future<Output = ()> + use<>, String> {
    let text = |error: std::io::Error| error.to_string();
    // The end is a socket that gets ready to read. Nobody reads from it.
    let socket = net::UnixStream::from(ending.as_fd().try_clone_to_owned().map_err(text)?);
    socket.set_nonblocking(true).map_err(text)?;
    let socket = UnixStream::from_std(socket).map_err(text)?;
    Ok(async move { drop(socket.readable().await) })
}
