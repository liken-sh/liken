//! The connection to mpv's socket.

use std::io;
use std::path::PathBuf;
use std::time::Duration;

use tokio::io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader};
use tokio::net::UnixStream;
use tokio::net::unix::{OwnedReadHalf, OwnedWriteHalf};
use tokio::sync::mpsc::{Sender, UnboundedReceiver};

/// The wait between two attempts to connect. mpv makes its socket shortly after it starts.
/// The kubelet starts mpv after this container, and to pull mpv's image or to prepare the
/// display can take minutes. So the attempts have no limit.
const RETRY: Duration = Duration::from_secs(1);

/// The longest line that the sidecar reads.
const LONGEST: u64 = 1 << 20;

pub enum FromMpv {
    Opened(OwnedWriteHalf),
    Line(String),
    /// mpv closed the socket, or a read failed.
    Closed(Option<io::Error>),
}

/// Connects to mpv, and passes each line on until the socket closes.
pub async fn read(path: PathBuf, to: Sender<FromMpv>) {
    let stream = loop {
        match UnixStream::connect(&path).await {
            Ok(stream) => break stream,
            Err(_) => tokio::time::sleep(RETRY).await,
        }
    };
    let (reader, writer) = stream.into_split();
    if to.send(FromMpv::Opened(writer)).await.is_err() {
        return;
    }
    let error = lines(reader, &to).await.err();
    let _ = to.send(FromMpv::Closed(error)).await;
}

// The name of a file can have bytes that are not UTF-8, and mpv writes them as they are.
async fn lines(reader: OwnedReadHalf, to: &Sender<FromMpv>) -> io::Result<()> {
    let mut reader = BufReader::new(reader);
    let mut line = Vec::new();
    loop {
        line.clear();
        let mut limited = (&mut reader).take(LONGEST);
        let length = limited.read_until(b'\n', &mut line).await?;
        if length == 0 {
            return Ok(());
        }
        if length as u64 == LONGEST {
            return Err(io::Error::other("a line is longer than 1 MiB"));
        }
        let line = String::from_utf8_lossy(&line).into_owned();
        if to.send(FromMpv::Line(line)).await.is_err() {
            return Ok(());
        }
    }
}

/// Writes each line, until the sender is gone.
pub async fn write(mut writer: OwnedWriteHalf, mut lines: UnboundedReceiver<String>) {
    while let Some(line) = lines.recv().await {
        if let Err(error) = writer.write_all(line.as_bytes()).await {
            eprintln!("command: writing a command to mpv: {error}");
            return;
        }
    }
}
