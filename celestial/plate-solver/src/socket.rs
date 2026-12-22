//! The Unix socket that the server listens on.

use std::fs;
use std::io::{Error, ErrorKind, Read, Write};
use std::os::unix::fs::{FileTypeExt, PermissionsExt};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::time::Duration;

/// Listens on a socket at a path.
///
/// A server that was killed leaves its socket behind, and a new server
/// can't bind to a path that exists. So this removes a socket that nobody
/// listens on. It doesn't remove anything else that is at the path, and it
/// doesn't take the path from a server that runs.
pub fn listen(path: &Path) -> Result<UnixListener, Error> {
    match fs::symlink_metadata(path) {
        Err(error) if error.kind() == ErrorKind::NotFound => {}
        Err(error) => return Err(error),
        Ok(file) if !file.file_type().is_socket() => {
            return Err(Error::new(
                ErrorKind::AlreadyExists,
                "the file is not a socket",
            ));
        }
        Ok(_) => match UnixStream::connect(path) {
            Ok(_) => {
                let error = "another server listens on the socket";
                return Err(Error::new(ErrorKind::AddrInUse, error));
            }
            Err(error) if error.kind() == ErrorKind::ConnectionRefused => fs::remove_file(path)?,
            Err(error) => return Err(error),
        },
    }
    let listener = UnixListener::bind(path)?;
    // A client needs to write to a socket to connect to it, and the other
    // containers of the pod can run as other users. The volume that has the
    // socket decides which containers reach it.
    fs::set_permissions(path, fs::Permissions::from_mode(0o666))?;
    listener.set_nonblocking(true)?;
    Ok(listener)
}

/// Asks the server at a path whether it is ready.
pub fn ready(path: &Path) -> Result<(), Error> {
    let mut server = UnixStream::connect(path)?;
    let limit = Some(Duration::from_secs(5));
    server.set_read_timeout(limit)?;
    server.set_write_timeout(limit)?;
    server.write_all(b"GET /ready HTTP/1.1\r\nHost: plate-solver\r\nConnection: close\r\n\r\n")?;
    let mut answer = String::new();
    server.read_to_string(&mut answer)?;
    let status = answer.lines().next().unwrap_or_default();
    if status.starts_with("HTTP/1.1 200 ") {
        return Ok(());
    }
    Err(Error::other(format!("the server answered {status:?}")))
}
