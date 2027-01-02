//! The TLS of an `mqtts://` bus address. The client presents the pod's
//! certificate from its `podCertificate` volume, and checks the broker's
//! certificate against the CA in its trust volume. The paths below are the
//! ones that `mqtt-operator`'s plan 03 sets for every client pod, so each
//! controller that runs a client mounts the volumes at the same paths.
//!
//! rumqttc keeps one `ClientConfig` for every connection that it makes. The
//! kubelet renews the pod's certificate, and the broker's CA can rotate,
//! while the client runs. So the certificate resolver reads the credential
//! bundle at each handshake, and the verifier reads the CA file at each
//! handshake. A reconnection after a renewal then uses the new files.

use std::path::PathBuf;
use std::sync::Arc;

use rustls::client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier};
use rustls::client::{ResolvesClientCert, WebPkiServerVerifier};
use rustls::crypto::CryptoProvider;
use rustls::pki_types::pem::PemObject;
use rustls::pki_types::{CertificateDer, PrivateKeyDer, ServerName, UnixTime};
use rustls::sign::CertifiedKey;
use rustls::{ClientConfig, RootCertStore};
use rustls::{DigitallySignedStruct, SignatureScheme};

use crate::log::Log;

/// The pod's key and certificate chain in one file, which the kubelet
/// writes at the `podCertificate` projection's `credentialBundlePath`: a
/// `PRIVATE KEY` block, then the `CERTIFICATE` blocks of the chain. The
/// kubelet makes a new key for each renewal and swaps the whole volume at
/// once. A client that read the key and the certificate from two files
/// could read one from before a swap and the other from after it, and one
/// read of the bundle returns a key and the certificate issued for it.
pub const CREDENTIAL_BUNDLE_FILE: &str = "/var/run/mqtt/certificate/credentialbundle.pem";

/// The CA of the broker's certificate, which the kubelet writes from the
/// `clusterTrustBundle` projection. A broker with no CA of its own in the
/// `Broker`'s status gets no trust volume, and the client then checks the
/// broker against the Mozilla roots of `webpki-roots`. The choice depends
/// on the volume's directory, and not on the file, so a read that finds no
/// file in a mounted volume refuses the broker, and the client connects
/// again after its wait.
pub const AUTHORITY_FILE: &str = "/var/run/mqtt/trust/ca.crt";

/// Where the client reads its TLS files. A test points it at files of its
/// own, through [`crate::Options::tls_files`].
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Files {
    pub bundle: PathBuf,
    pub authority: PathBuf,
}

impl Files {
    /// The paths where the operators mount the volumes.
    pub fn mounted() -> Self {
        Self {
            bundle: CREDENTIAL_BUNDLE_FILE.into(),
            authority: AUTHORITY_FILE.into(),
        }
    }
}

/// The TLS settings of every connection to an `mqtts://` broker. The
/// `aws-lc-rs` provider, with this crate's `prefer-post-quantum` feature,
/// offers the hybrid key exchange X25519MLKEM768 first. The client accepts
/// TLS 1.2 as well as 1.3, because a broker outside the cluster can have
/// an older TLS.
pub(crate) fn client_config(files: &Files, log: Log) -> ClientConfig {
    let provider = Arc::new(rustls::crypto::aws_lc_rs::default_provider());
    let authority = Authority {
        path: files.authority.clone(),
        provider: Arc::clone(&provider),
    };
    let identity = Identity {
        bundle: files.bundle.clone(),
        provider: Arc::clone(&provider),
        log,
    };
    let mut config = ClientConfig::builder_with_provider(provider)
        .with_protocol_versions(&[&rustls::version::TLS13, &rustls::version::TLS12])
        .expect("the aws-lc-rs provider has cipher suites for TLS 1.2 and 1.3")
        // `dangerous` is rustls's name for any verifier of the caller's own.
        // `Authority` checks the broker with rustls's WebPKI verifier, and
        // only reads the CA file first.
        .dangerous()
        .with_custom_certificate_verifier(Arc::new(authority))
        .with_client_cert_resolver(Arc::new(identity));
    // A resumed TLS session keeps the identity of the session that it
    // resumes, and the client sends no certificate in it. The broker would
    // then go on seeing the certificate from before a renewal, so each
    // connection makes a full handshake and presents the current files.
    config.resumption = rustls::client::Resumption::disabled();
    config
}

/// Reads the pod's credential bundle at each handshake.
#[derive(Debug)]
struct Identity {
    bundle: PathBuf,
    provider: Arc<CryptoProvider>,
    log: Log,
}

impl Identity {
    fn load(&self) -> Result<Arc<CertifiedKey>, String> {
        let path = self.bundle.display();
        let bundle = std::fs::read(&self.bundle)
            .map_err(|error| format!("reading the credential bundle {path}: {error}"))?;
        // Each reader skips the PEM blocks of the other kind.
        let chain = CertificateDer::pem_slice_iter(&bundle)
            .collect::<Result<Vec<_>, _>>()
            .map_err(|error| {
                format!("reading the certificates of the credential bundle {path}: {error}")
            })?;
        if chain.is_empty() {
            return Err(format!(
                "the credential bundle {path} contains no certificate"
            ));
        }
        let private = PrivateKeyDer::from_pem_slice(&bundle)
            .map_err(|error| format!("reading the key of the credential bundle {path}: {error}"))?;
        // `from_der` also checks that the key belongs to the certificate, so
        // a bundle that something other than the kubelet wrote with a key of
        // another certificate presents nothing.
        CertifiedKey::from_der(chain, private, &self.provider)
            .map(Arc::new)
            .map_err(|error| {
                format!(
                    "the key in the credential bundle {path} is not the key of its certificate: {error}"
                )
            })
    }
}

impl ResolvesClientCert for Identity {
    fn resolve(
        &self,
        _root_hint_subjects: &[&[u8]],
        _sigschemes: &[SignatureScheme],
    ) -> Option<Arc<CertifiedKey>> {
        // The broker asked for a certificate. Without one, the broker
        // refuses the connection, and the client logs that refusal and
        // connects again after its wait.
        self.load()
            .inspect_err(|error| {
                self.log
                    .line(&format!("the client presents no certificate: {error}"))
            })
            .ok()
    }

    fn has_certs(&self) -> bool {
        true
    }
}

/// Reads the broker's CA at each handshake, and checks the broker's
/// certificate with rustls's own WebPKI verifier.
#[derive(Debug)]
struct Authority {
    path: PathBuf,
    provider: Arc<CryptoProvider>,
}

impl Authority {
    /// A WebPKI verifier with the roots in the CA file, or with the Mozilla
    /// roots when the pod has no trust volume.
    fn verifier(&self) -> Result<Arc<WebPkiServerVerifier>, rustls::Error> {
        let path = self.path.display();
        let roots = match std::fs::read(&self.path) {
            Ok(pem) => {
                let mut roots = RootCertStore::empty();
                for certificate in CertificateDer::pem_slice_iter(&pem) {
                    let certificate = certificate.map_err(|error| {
                        rustls::Error::General(format!("reading the broker's CA {path}: {error}"))
                    })?;
                    roots.add(certificate)?;
                }
                if roots.is_empty() {
                    return Err(rustls::Error::General(format!(
                        "the broker's CA {path} contains no certificate"
                    )));
                }
                roots
            }
            Err(error)
                if error.kind() == std::io::ErrorKind::NotFound
                    && self.path.parent().is_some_and(|trust| {
                        std::fs::metadata(trust)
                            .is_err_and(|error| error.kind() == std::io::ErrorKind::NotFound)
                    }) =>
            {
                RootCertStore {
                    roots: webpki_roots::TLS_SERVER_ROOTS.to_vec(),
                }
            }
            Err(error) => {
                return Err(rustls::Error::General(format!(
                    "reading the broker's CA {path}: {error}"
                )));
            }
        };
        WebPkiServerVerifier::builder_with_provider(Arc::new(roots), Arc::clone(&self.provider))
            .build()
            .map_err(|error| rustls::Error::General(error.to_string()))
    }
}

impl ServerCertVerifier for Authority {
    fn verify_server_cert(
        &self,
        end_entity: &CertificateDer<'_>,
        intermediates: &[CertificateDer<'_>],
        server_name: &ServerName<'_>,
        ocsp_response: &[u8],
        now: UnixTime,
    ) -> Result<ServerCertVerified, rustls::Error> {
        self.verifier()?.verify_server_cert(
            end_entity,
            intermediates,
            server_name,
            ocsp_response,
            now,
        )
    }

    fn verify_tls12_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls12_signature(
            message,
            cert,
            dss,
            &self.provider.signature_verification_algorithms,
        )
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls13_signature(
            message,
            cert,
            dss,
            &self.provider.signature_verification_algorithms,
        )
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.provider
            .signature_verification_algorithms
            .supported_schemes()
    }
}

#[cfg(test)]
mod tests;
