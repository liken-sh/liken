//! The TLS server of a program that serves one caller with the certificate that
//! the kubelet wrote into its pod, from a podCertificate projection and a
//! clusterTrustBundle projection.
//!
//! The settings of the connection are fixed: TLS 1.3, the hybrid post-quantum key
//! exchange groups, and a client certificate that names one ServiceAccount. So no
//! setting of a deployment can make the connection weaker.
//!
//! The kubelet replaces both files before the leaf ends and when a CA of the signer
//! changes. [`PodTls`] reads them again at each handshake, so the server always
//! presents its current leaf and trusts the current CAs, with no timer and no watch.
//!
//! The Go package in the same directory is the other end of the connection.

#[cfg(feature = "authority")]
pub mod authority;
mod caller;
mod files;
mod listener;
mod server;

pub use caller::service_account_uri;
pub use listener::serve;
pub use server::{HANDSHAKE_TIMEOUT, PodTls, Refused};
