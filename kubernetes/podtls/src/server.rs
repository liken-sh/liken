//! The handshake.

use crate::caller::OnlyCaller;
use crate::files;
use rustls::crypto::{CryptoProvider, aws_lc_rs};
use rustls::server::{NoServerSessionStorage, WebPkiClientVerifier};
use rustls::sign::CertifiedKey;
use rustls::{NamedGroup, ServerConfig};
use std::fmt;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncWrite};
use tokio::time::timeout;
use tokio_rustls::TlsAcceptor;
use tokio_rustls::server::TlsStream;

/// How long a client has for its handshake. A client that sends nothing would otherwise
/// keep its connection open until the server stops.
pub const HANDSHAKE_TIMEOUT: Duration = Duration::from_secs(10);

/// Why a handshake didn't complete.
#[derive(Debug)]
pub struct Refused(String);

impl fmt::Display for Refused {
    fn fmt(&self, to: &mut fmt::Formatter<'_>) -> fmt::Result {
        to.write_str(&self.0)
    }
}

impl std::error::Error for Refused {}

/// The server's side of the connection: where its files are, and who may call.
#[derive(Debug)]
pub struct PodTls {
    provider: Arc<CryptoProvider>,
    credentials: PathBuf,
    trust: PathBuf,
    caller: Arc<str>,
}

impl PodTls {
    /// Presents the leaf in `credentials`, and admits only a client whose leaf a CA in
    /// `trust` signed and whose one URI is `caller`. See
    /// [`service_account_uri`](crate::service_account_uri).
    pub fn new(
        credentials: impl Into<PathBuf>,
        trust: impl Into<PathBuf>,
        caller: impl Into<Arc<str>>,
    ) -> Self {
        let groups = vec![
            aws_lc_rs::kx_group::X25519MLKEM768,
            aws_lc_rs::kx_group::SECP256R1MLKEM768,
            aws_lc_rs::kx_group::SECP384R1MLKEM1024,
        ];
        PodTls {
            provider: Arc::new(CryptoProvider {
                kx_groups: groups,
                ..aws_lc_rs::default_provider()
            }),
            credentials: credentials.into(),
            trust: trust.into(),
            caller: caller.into(),
        }
    }

    /// Whether the server has a leaf that it can present, with the key of that leaf.
    pub fn has_leaf(&self) -> bool {
        files::credential(&self.credentials)
            .is_ok_and(|(leaf, key)| CertifiedKey::from_der(leaf, key, &self.provider).is_ok())
    }

    /// Completes the handshake of one connection. It returns the connection and the name of
    /// the key exchange group, as IANA registers it.
    pub async fn accept<S>(&self, stream: S) -> Result<(TlsStream<S>, &'static str), Refused>
    where
        S: AsyncRead + AsyncWrite + Unpin,
    {
        let config = self.config().map_err(Refused)?;
        let handshake = TlsAcceptor::from(Arc::new(config)).accept(stream);
        let stream = timeout(HANDSHAKE_TIMEOUT, handshake)
            .await
            .map_err(|_| {
                Refused(format!(
                    "the client didn't complete the handshake within {} seconds",
                    HANDSHAKE_TIMEOUT.as_secs()
                ))
            })?
            .map_err(|error| Refused(error.to_string()))?;
        let group = stream.get_ref().1.negotiated_key_exchange_group();
        let group = group.map_or("", |group| group_name(group.name()));
        Ok((stream, group))
    }

    /// Reads the files again, and makes the configuration of one handshake.
    fn config(&self) -> Result<ServerConfig, String> {
        let trust = files::trust(&self.trust)?;
        let chain = WebPkiClientVerifier::builder_with_provider(trust, self.provider.clone())
            .build()
            .map_err(|error| error.to_string())?;
        let caller = OnlyCaller {
            chain,
            caller: self.caller.clone(),
        };
        let (leaf, key) = files::credential(&self.credentials)?;
        let mut config = ServerConfig::builder_with_provider(self.provider.clone())
            .with_protocol_versions(&[&rustls::version::TLS13])
            .map_err(|error| error.to_string())?
            .with_client_cert_verifier(Arc::new(caller))
            .with_single_cert(leaf, key)
            .map_err(|error| error.to_string())?;
        // A client that resumes a session presents no certificate, so each connection makes
        // a full handshake against the CAs of that time.
        config.send_tls13_tickets = 0;
        config.session_storage = Arc::new(NoServerSessionStorage {});
        Ok(config)
    }
}

/// The name of a group in IANA's registry, which a metric's label has. The Go package has the
/// same names.
fn group_name(group: NamedGroup) -> &'static str {
    match group {
        NamedGroup::X25519MLKEM768 => "X25519MLKEM768",
        NamedGroup::secp256r1MLKEM768 => "SecP256r1MLKEM768",
        NamedGroup::secp384r1MLKEM1024 => "SecP384r1MLKEM1024",
        _ => "",
    }
}
