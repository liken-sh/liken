//! The way from a pod to the API server: its address, its CA, and the token of the pod's
//! ServiceAccount.
//!
//! kube has all of this in its `Config`, and that needs the file `namespace` beside the
//! token. The volume that the operator projects has only the token and the CA.

use super::Cluster;
use http::header::{AUTHORIZATION, HeaderValue, USER_AGENT};
use http::uri::{Authority, Scheme};
use http::{Request, Uri};
use hyper_rustls::HttpsConnector;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::{Connect, HttpConnector};
use hyper_util::rt::{TokioExecutor, TokioTimer};
use kube::client::Body;
use rustls::pki_types::CertificateDer;
use rustls::pki_types::pem::PemObject;
use rustls::{ClientConfig, RootCertStore};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;
use tokio::time::timeout;
use tower::{BoxError, ServiceExt, service_fn};

/// The name in the audit log of the API server, and in the `managedFields` of what the space bar
/// writes.
const PROGRAM: &str = concat!("studio-control/", env!("CARGO_PKG_VERSION"));

/// Where the kubelet puts the token and the CA.
pub const SERVICE_ACCOUNT: &str = "/var/run/secrets/kubernetes.io/serviceaccount";

/// How long a connection can take to come up.
const DIAL_LIMIT: Duration = Duration::from_secs(5);

/// The same with its TLS handshake, which has no limit of its own.
const CONNECT_LIMIT: Duration = Duration::from_secs(10);

/// A watch without changes looks the same on a connection that is dead. So after
/// `PING_AFTER` of silence the client asks, and it closes the connection when nothing
/// answers within `PING_LIMIT`.
const PING_AFTER: Duration = Duration::from_secs(5);
const PING_LIMIT: Duration = Duration::from_secs(3);

/// What a pod knows about its API server.
#[derive(Debug, Clone)]
pub struct InCluster {
    /// Such as `10.43.0.1:443`.
    pub server: String,
    /// The directory with `token` and `ca.crt`.
    pub credentials: PathBuf,
}

impl InCluster {
    /// The API server that the kubelet named in the environment.
    pub fn from_environment() -> Result<Self, String> {
        let read = |name| std::env::var(name).ok().filter(|value| !value.is_empty());
        let (Some(host), Some(port)) = (
            read("KUBERNETES_SERVICE_HOST"),
            read("KUBERNETES_SERVICE_PORT"),
        ) else {
            return Err(
                "not running in a cluster: KUBERNETES_SERVICE_HOST or KUBERNETES_SERVICE_PORT is not set"
                    .to_string(),
            );
        };
        // An IPv6 address needs its brackets in a URL.
        let host = if host.contains(':') {
            format!("[{host}]")
        } else {
            host
        };
        Ok(Self {
            server: format!("{host}:{port}"),
            credentials: SERVICE_ACCOUNT.into(),
        })
    }

    /// Builds the client. It has to be called in a tokio runtime, and it connects with the
    /// first request.
    pub fn connect(&self) -> Result<Cluster, String> {
        let server: Authority = self
            .server
            .parse()
            .map_err(|error| format!("the address {} of the API server: {error}", self.server))?;
        let tls = trust(&self.credentials.join("ca.crt"))?;

        let mut address = HttpConnector::new();
        address.enforce_http(false);
        address.set_connect_timeout(Some(DIAL_LIMIT));
        address.set_keepalive(Some(Duration::from_secs(10)));
        address.set_nodelay(true);

        let one = hyper_rustls::HttpsConnectorBuilder::new()
            .with_tls_config(tls.clone())
            .https_only()
            .enable_http1()
            .wrap_connector(address.clone());
        let requests = Client::builder(TokioExecutor::new())
            .pool_timer(TokioTimer::new())
            .pool_idle_timeout(Duration::from_secs(30))
            .build(limited(one));

        let many = hyper_rustls::HttpsConnectorBuilder::new()
            .with_tls_config(tls)
            .https_only()
            .enable_all_versions()
            .wrap_connector(address);
        let watches = Client::builder(TokioExecutor::new())
            .timer(TokioTimer::new())
            .http2_keep_alive_interval(PING_AFTER)
            .http2_keep_alive_timeout(PING_LIMIT)
            .build(limited(many));

        let token = self.credentials.join("token");
        Ok(Cluster::of(
            authorized(requests, server.clone(), token.clone()),
            authorized(watches, server, token),
        ))
    }
}

/// Gives up a connection that isn't there within `CONNECT_LIMIT`. Something can take it and
/// never answer the handshake.
fn limited(connector: HttpsConnector<HttpConnector>) -> impl Connect + Clone + Send + Sync {
    service_fn(move |server: Uri| {
        let connector = connector.clone();
        Box::pin(async move {
            match timeout(CONNECT_LIMIT, connector.oneshot(server)).await {
                Ok(connected) => connected,
                Err(_) => {
                    let limit = CONNECT_LIMIT.as_secs();
                    Err(BoxError::from(format!("no connection within {limit} s")))
                }
            }
        })
    })
}

/// Adds the address and the token to each request. The token file is read each time,
/// because the kubelet writes a new one before the old one runs out.
fn authorized(
    client: Client<impl Connect + Clone + Send + Sync + 'static, Body>,
    server: Authority,
    token: PathBuf,
) -> kube::Client {
    let service = service_fn(move |request: Request<Body>| {
        let (client, server, token) = (client.clone(), server.clone(), token.clone());
        async move {
            let request = prepare(request, &server, &token).await?;
            client.oneshot(request).await.map_err(BoxError::from)
        }
    });
    kube::Client::new(service, "")
}

async fn prepare(
    mut request: Request<Body>,
    server: &Authority,
    token: &Path,
) -> Result<Request<Body>, BoxError> {
    let secret = tokio::fs::read_to_string(token)
        .await
        .map_err(|error| format!("reading service account token: {error}"))?;
    let mut bearer = HeaderValue::try_from(format!("Bearer {}", secret.trim_end()))
        .map_err(|_| "the service account token isn't a valid header")?;
    bearer.set_sensitive(true);
    request.headers_mut().insert(AUTHORIZATION, bearer);
    let program = HeaderValue::from_static(PROGRAM);
    request.headers_mut().insert(USER_AGENT, program);
    let mut parts = std::mem::take(request.uri_mut()).into_parts();
    parts.scheme = Some(Scheme::HTTPS);
    parts.authority = Some(server.clone());
    *request.uri_mut() = Uri::from_parts(parts)?;
    Ok(request)
}

/// Trusts only the CA of the cluster.
fn trust(file: &Path) -> Result<ClientConfig, String> {
    let shown = file.display();
    let pem =
        std::fs::read(file).map_err(|error| format!("reading service account CA: {error}"))?;
    let mut roots = RootCertStore::empty();
    for certificate in CertificateDer::pem_slice_iter(&pem) {
        let certificate = certificate.map_err(|error| format!("reading {shown}: {error}"))?;
        roots
            .add(certificate)
            .map_err(|error| format!("reading {shown}: {error}"))?;
    }
    if roots.is_empty() {
        return Err(format!("{shown} contains no certificates"));
    }
    let provider = Arc::new(rustls::crypto::aws_lc_rs::default_provider());
    Ok(ClientConfig::builder_with_provider(provider)
        .with_protocol_versions(&[&rustls::version::TLS13, &rustls::version::TLS12])
        .expect("aws-lc-rs has cipher suites for TLS 1.2 and 1.3")
        .with_root_certificates(roots)
        .with_no_client_auth())
}
