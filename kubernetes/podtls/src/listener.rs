//! The connections of a server.

use crate::{PodTls, Refused};
use std::future::Future;
use std::sync::Arc;
use std::time::Duration;
use tokio::net::{TcpListener, TcpStream};
use tokio_rustls::server::TlsStream;

/// How long the server waits after an accept that failed. The usual cause is that the process
/// has no free file descriptor, and then the next accept fails at once too.
const ACCEPT_RETRY: Duration = Duration::from_millis(100);

/// Serves each connection in a task of its own, so a slow client doesn't delay the next one.
/// `seen` gets the key exchange group of each handshake, or why it was refused, and `each`
/// serves a connection whose client is the caller.
pub async fn serve<S, E, F>(listener: TcpListener, tls: Arc<PodTls>, seen: S, each: E)
where
    S: Fn(Result<&'static str, &Refused>) + Clone + Send + 'static,
    E: Fn(TlsStream<TcpStream>) -> F + Clone + Send + 'static,
    F: Future<Output = ()> + Send + 'static,
{
    loop {
        let Ok((stream, _)) = listener.accept().await else {
            tokio::time::sleep(ACCEPT_RETRY).await;
            continue;
        };
        // A response leaves in small pieces, and each one is to leave at once.
        let _ = stream.set_nodelay(true);
        let (tls, seen, each) = (tls.clone(), seen.clone(), each.clone());
        tokio::spawn(async move {
            match tls.accept(stream).await {
                Ok((stream, group)) => {
                    seen(Ok(group));
                    each(stream).await;
                }
                Err(refused) => seen(Err(&refused)),
            }
        });
    }
}
