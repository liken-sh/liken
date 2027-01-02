//! The files that the kubelet writes.

use rustls::RootCertStore;
use rustls::pki_types::pem::PemObject;
use rustls::pki_types::{CertificateDer, PrivateKeyDer};
use std::fs;
use std::path::Path;
use std::sync::Arc;

/// A leaf with the chain behind it, and its private key.
pub(crate) type Credential = (Vec<CertificateDer<'static>>, PrivateKeyDer<'static>);

/// Reads the credential bundle of a podCertificate projection: the private key and the
/// certificate chain in one PEM file.
pub(crate) fn credential(path: &Path) -> Result<Credential, String> {
    let fault = |why: String| format!("reading the credential bundle {}: {why}", path.display());
    let bundle = fs::read(path).map_err(|error| fault(error.to_string()))?;
    let chain: Vec<_> = CertificateDer::pem_slice_iter(&bundle)
        .collect::<Result<_, _>>()
        .map_err(|error| fault(error.to_string()))?;
    if chain.is_empty() {
        return Err(fault("it has no certificate".to_string()));
    }
    let key = PrivateKeyDer::from_pem_slice(&bundle).map_err(|error| fault(error.to_string()))?;
    Ok((chain, key))
}

/// Reads the CA certificates of a clusterTrustBundle projection. A file with no CA is an
/// error, so a server with no trust says so and refuses every client.
pub(crate) fn trust(path: &Path) -> Result<Arc<RootCertStore>, String> {
    let fault = |why: String| format!("reading the trust bundle {}: {why}", path.display());
    let bundle = fs::read(path).map_err(|error| fault(error.to_string()))?;
    let mut store = RootCertStore::empty();
    for ca in CertificateDer::pem_slice_iter(&bundle) {
        let ca = ca.map_err(|error| fault(error.to_string()))?;
        store.add(ca).map_err(|error| fault(error.to_string()))?;
    }
    if store.is_empty() {
        return Err(fault("it has no CA certificate".to_string()));
    }
    Ok(Arc::new(store))
}
