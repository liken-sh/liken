//! A CA of a test's own, which writes the files that the kubelet writes, and the client
//! that a Go API is.

use rcgen::{
    BasicConstraints, CertificateParams, DnType, ExtendedKeyUsagePurpose, IsCa, Issuer, KeyPair,
    KeyUsagePurpose, SanType, date_time_ymd,
};
use rustls::crypto::{CryptoProvider, SupportedKxGroup, aws_lc_rs};
use rustls::pki_types::pem::PemObject;
use rustls::pki_types::{CertificateDer, PrivateKeyDer};
use rustls::{ClientConfig, RootCertStore, SupportedProtocolVersion};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use tempfile::TempDir;

/// The key of a CA. The signer of an operator has an ML-DSA-87 key unless a person sets the
/// other one.
#[derive(Clone, Copy, Debug)]
pub enum CaKey {
    /// ML-DSA-87.
    MlDsa87,
    /// ECDSA on the curve P-384.
    EcdsaP384,
}

/// What a leaf says.
#[derive(Clone, Debug)]
pub struct Leaf {
    /// The DNS names.
    pub dns: Vec<String>,
    /// The URIs.
    pub uris: Vec<String>,
    /// Whether the leaf is good for a server and not for a client.
    pub serving: bool,
    /// Whether the leaf's time is over.
    pub expired: bool,
}

impl Leaf {
    /// The leaf of a server with one name.
    pub fn serving(name: &str) -> Self {
        Leaf {
            dns: vec![name.to_string()],
            uris: Vec::new(),
            serving: true,
            expired: false,
        }
    }

    /// The leaf of a client with these URIs.
    pub fn client(uris: &[&str]) -> Self {
        Leaf {
            dns: Vec::new(),
            uris: uris.iter().map(ToString::to_string).collect(),
            serving: false,
            expired: false,
        }
    }
}

/// A CA and a directory for its files.
#[derive(Debug)]
pub struct Authority {
    issuer: Issuer<'static, KeyPair>,
    certificate: String,
    directory: TempDir,
}

fn p384() -> KeyPair {
    KeyPair::generate_for(&rcgen::PKCS_ECDSA_P384_SHA384).expect("generating a key")
}

impl Authority {
    /// A new CA.
    pub fn new(key: CaKey) -> Self {
        let key = match key {
            CaKey::MlDsa87 => {
                KeyPair::generate_for(&rcgen::PKCS_ML_DSA_87).expect("generating a key")
            }
            CaKey::EcdsaP384 => p384(),
        };
        let mut params = CertificateParams::default();
        params
            .distinguished_name
            .push(DnType::CommonName, "test CA");
        params.is_ca = IsCa::Ca(BasicConstraints::Constrained(0));
        params.key_usages = vec![KeyUsagePurpose::KeyCertSign];
        let certificate = params.self_signed(&key).expect("signing the CA").pem();
        Authority {
            issuer: Issuer::new(params, key),
            certificate,
            directory: tempfile::tempdir().expect("making a directory"),
        }
    }

    /// The path of a file in the directory of this CA.
    pub fn path(&self, name: &str) -> PathBuf {
        self.directory.path().join(name)
    }

    /// The bytes of a credential bundle: the key, and then the leaf.
    pub fn credentials(&self, leaf: &Leaf) -> String {
        let key = p384();
        let mut params = CertificateParams::new(leaf.dns.clone()).expect("naming the leaf");
        for uri in &leaf.uris {
            let uri = uri.as_str().try_into().expect("naming the leaf");
            params.subject_alt_names.push(SanType::URI(uri));
        }
        params.key_usages = vec![KeyUsagePurpose::DigitalSignature];
        params.extended_key_usages = vec![match leaf.serving {
            true => ExtendedKeyUsagePurpose::ServerAuth,
            false => ExtendedKeyUsagePurpose::ClientAuth,
        }];
        if leaf.expired {
            params.not_before = date_time_ymd(2020, 1, 1);
            params.not_after = date_time_ymd(2020, 1, 8);
        }
        let signed = params
            .signed_by(&key, &self.issuer)
            .expect("signing the leaf");
        key.serialize_pem() + &signed.pem()
    }

    /// Writes a credential bundle, and returns its path.
    pub fn write_credentials(&self, name: &str, leaf: &Leaf) -> PathBuf {
        let path = self.path(name);
        fs::write(&path, self.credentials(leaf)).expect("writing the credentials");
        path
    }

    /// The bytes of the trust bundle.
    pub fn trust(&self) -> String {
        self.certificate.clone()
    }

    /// Writes the trust bundle, and returns its path.
    pub fn write_trust(&self) -> PathBuf {
        let path = self.path("trust.pem");
        fs::write(&path, self.trust()).expect("writing the trust bundle");
        path
    }

    /// A client that trusts this CA. Without credentials it has no leaf.
    pub fn client(
        &self,
        credentials: Option<&Path>,
        groups: &[&'static dyn SupportedKxGroup],
        versions: &[&'static SupportedProtocolVersion],
    ) -> Arc<ClientConfig> {
        let provider = CryptoProvider {
            kx_groups: groups.to_vec(),
            ..aws_lc_rs::default_provider()
        };
        let mut roots = RootCertStore::empty();
        let ca = CertificateDer::from_pem_slice(self.certificate.as_bytes());
        roots
            .add(ca.expect("reading the CA"))
            .expect("trusting the CA");
        let config = ClientConfig::builder_with_provider(Arc::new(provider))
            .with_protocol_versions(versions)
            .expect("the versions of the client")
            .with_root_certificates(roots);
        Arc::new(match credentials {
            None => config.with_no_client_auth(),
            Some(path) => {
                let bundle = fs::read(path).expect("reading the credentials");
                let chain =
                    CertificateDer::pem_slice_iter(&bundle).map(|leaf| leaf.expect("a leaf"));
                let key = PrivateKeyDer::from_pem_slice(&bundle).expect("a key");
                config
                    .with_client_auth_cert(chain.collect(), key)
                    .expect("the client's leaf")
            }
        })
    }
}
