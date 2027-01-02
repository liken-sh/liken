//! The client that reaches a server.

use std::ffi::OsString;
use std::fs::File;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::sync::Arc;

use ureq::http;
use ureq::tls::{Certificate, PemItem, RootCerts, TlsConfig, parse_pem};

use super::query::sendable;
use super::{Method, Request, Response, Transport, redirect};

/// The version of this build, which the image build sets.
const VERSION: &str = match option_env!("LIBRARY_PROGRAMS_VERSION") {
    Some(version) => version,
    None => "dev",
};

/// How this program names itself to a server that asks for it, with the version of the build and
/// the page of the project.
pub fn user_agent() -> String {
    format!("library-operator/{VERSION} (https://liken.sh)")
}

/// The certificate authorities that the image has, and the variable that names another file.
const ROOTS: &str = "/etc/ssl/certs/ca-certificates.crt";
const ROOTS_VARIABLE: &str = "SSL_CERT_FILE";

fn roots_file(named: Option<OsString>) -> PathBuf {
    named
        .filter(|path| !path.is_empty())
        .map_or_else(|| ROOTS.into(), PathBuf::from)
}

/// The certificates in a file. A file that is not there has none, and then every HTTPS request
/// fails and a plain HTTP one still works.
fn roots(path: &Path) -> Vec<Certificate<'static>> {
    let bundle = std::fs::read(path).unwrap_or_default();
    parse_pem(&bundle)
        .filter_map(|item| match item {
            Ok(PemItem::Certificate(certificate)) => Some(certificate),
            _ => None,
        })
        .collect()
}

/// A client that keeps its connections, and goes on to where a server sends it. Each other answer
/// comes back whatever its status is.
pub struct Agent(ureq::Agent);

impl Agent {
    /// Trusts the authorities in the file that SSL_CERT_FILE names, or in the bundle of the image.
    pub fn new() -> Self {
        Self::trusting(&roots_file(std::env::var_os(ROOTS_VARIABLE)))
    }

    /// Trusts the authorities in this PEM file, and no other.
    pub fn trusting(file: &Path) -> Self {
        // The program builds no other provider, and without one ureq finds none.
        let provider = Arc::new(rustls::crypto::aws_lc_rs::default_provider());
        let tls = TlsConfig::builder()
            .unversioned_rustls_crypto_provider(provider)
            .root_certs(RootCerts::Specific(Arc::new(roots(file))))
            .build();
        let settings = ureq::Agent::config_builder()
            .http_status_as_error(false)
            // ureq drops the key at each redirect to plain HTTP, and sends no body a second time.
            // `redirect::follow` goes on.
            .max_redirects(0)
            // No request says which types it takes, unless its own headers do.
            .accept("")
            .tls_config(tls);
        Agent(settings.build().into())
    }

    fn answer(&self, request: &Request) -> Result<http::Response<ureq::Body>, ureq::Error> {
        let method = match request.method {
            Method::Get => http::Method::GET,
            Method::Post => http::Method::POST,
            Method::Put => http::Method::PUT,
            Method::Delete => http::Method::DELETE,
        };
        let mut built = http::Request::builder()
            .method(method)
            .uri(sendable(&request.full_address()));
        for (name, value) in request.full_headers() {
            built = built.header(name, value);
        }
        if let Some(file) = &request.file {
            let file = File::open(file)?;
            return self.0.run(self.timed(request, built.body(file)?));
        }
        // A method without a body refuses one, also an empty one.
        match request.method {
            Method::Get | Method::Delete => self.0.run(self.timed(request, built.body(())?)),
            Method::Post | Method::Put => self
                .0
                .run(self.timed(request, built.body(&request.body[..])?)),
        }
    }

    fn timed<B: ureq::AsSendBody>(
        &self,
        request: &Request,
        built: http::Request<B>,
    ) -> http::Request<B> {
        let settings = self.0.configure_request(built);
        let time = Some(request.time);
        if !request.long_body {
            return settings.timeout_global(time).build();
        }
        settings
            .timeout_resolve(time)
            .timeout_connect(time)
            .timeout_send_request(time)
            .timeout_recv_response(time)
            .build()
    }
}

impl Default for Agent {
    fn default() -> Self {
        Self::new()
    }
}

impl Transport for Agent {
    fn send(&self, request: &Request) -> Result<Response, String> {
        redirect::follow(request, |request| self.once(request))
    }
}

impl Agent {
    /// Sends one request, and returns the answer also where it leads to another address.
    fn once(&self, request: &Request) -> Result<Response, String> {
        let answer = self
            .answer(request)
            .map_err(|error| request.redacted(&reason(&error)))?;
        let headers = answer.headers().iter().map(|(name, value)| {
            (
                name.as_str().to_string(),
                String::from_utf8_lossy(value.as_bytes()).into_owned(),
            )
        });
        Ok(Response {
            status: answer.status().as_u16(),
            headers: headers.collect(),
            body: Box::new(answer.into_body().into_reader()) as Box<dyn Read + Send>,
        })
    }
}

/// Says why a request failed. Two of the errors have the address in their text.
fn reason(error: &ureq::Error) -> String {
    match error {
        ureq::Error::BadUri(_) | ureq::Error::Http(_) => "the address is not a URL".to_string(),
        error => error.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::http::{Key, Secret};
    use std::io::{BufRead, BufReader, Write};
    use std::net::TcpListener;
    use std::time::Duration;

    const LONG: Duration = Duration::from_secs(60);

    /// Answers one request with this text, and returns what came.
    fn serve(answer: String) -> (String, std::thread::JoinHandle<String>) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = format!("http://{}", listener.local_addr().unwrap());
        let served = std::thread::spawn(move || {
            let (stream, _) = listener.accept().unwrap();
            let mut reader = BufReader::new(stream);
            let (mut came, mut length) = (String::new(), 0);
            loop {
                let mut line = String::new();
                reader.read_line(&mut line).unwrap();
                if let Some(value) = line.to_lowercase().strip_prefix("content-length: ") {
                    length = value.trim().parse().unwrap();
                }
                came += &line;
                if line.trim().is_empty() {
                    break;
                }
            }
            let mut body = vec![0; length];
            reader.read_exact(&mut body).unwrap();
            came += &String::from_utf8(body).unwrap();
            reader.get_mut().write_all(answer.as_bytes()).unwrap();
            came
        });
        (address, served)
    }

    #[test]
    fn a_refusal_is_an_answer() {
        let (address, served) = serve(
            "HTTP/1.1 429 Slow\r\nRetry-After: 7\r\nContent-Length: 4\r\n\r\nwait".to_string(),
        );
        let mut request = Request::get(format!("{address}/find"), LONG);
        request.key = Some(Key::Query("apikey", Secret::new("s3cret")));
        let mut answer = Agent::default().send(&request).unwrap();
        assert_eq!(
            (answer.status, answer.header("retry-after")),
            (429, Some("7"))
        );
        assert!(!answer.is_success());
        let mut body = String::new();
        answer.body.read_to_string(&mut body).unwrap();
        assert_eq!(body, "wait");
        assert!(
            served
                .join()
                .unwrap()
                .starts_with("GET /find?apikey=s3cret HTTP/1.1\r\n")
        );
    }

    fn leads_to(status: u16, address: &str) -> String {
        format!(
            "HTTP/1.1 {status} Else\r\nLocation: {address}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
        )
    }

    /// A POST with a key in a header.
    fn update(address: String) -> Request {
        Request {
            method: Method::Post,
            key: Some(Key::Header("authorization", "", Secret::new("s3cret"))),
            body: b"{}".to_vec(),
            ..Request::get(address, LONG)
        }
    }

    #[test]
    fn a_request_goes_on_to_another_address_of_its_host() {
        for (status, first_line, body) in [(302, "GET /a", ""), (307, "POST /a", "{}")] {
            let (new, came) = serve("HTTP/1.1 204 None\r\n\r\n".to_string());
            let (old, first) = serve(leads_to(status, &format!("{new}/a")));
            assert!(Agent::new().send(&update(old)).unwrap().is_success());
            assert!(first.join().unwrap().starts_with("POST / "));
            let came = came.join().unwrap();
            assert!(came.starts_with(first_line) && came.ends_with(&format!("\r\n\r\n{body}")));
            assert!(came.contains("authorization: s3cret\r\n"), "{came}");
        }
    }

    #[test]
    fn another_host_never_gets_the_key() {
        let (new, came) = serve("HTTP/1.1 204 None\r\n\r\n".to_string());
        let (old, _) = serve(leads_to(307, &new.replace("127.0.0.1", "localhost")));
        assert!(Agent::new().send(&update(old)).unwrap().is_success());
        let came = came.join().unwrap();
        assert!(came.ends_with("{}") && !came.contains("s3cret"), "{came}");
    }

    #[test]
    fn a_server_that_leads_in_a_circle_is_an_error() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = format!("http://{}", listener.local_addr().unwrap());
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let mut stream = stream.unwrap();
                assert!(stream.read(&mut [0; 4096]).unwrap() > 0);
                stream
                    .write_all(leads_to(302, "/s3cret").as_bytes())
                    .unwrap();
            }
        });
        let error = Agent::new().send(&update(address)).err().unwrap();
        assert_eq!(error, "the server sent the request on 10 times");
    }

    #[test]
    fn a_file_goes_out_as_the_body_at_each_address() {
        let (new, came) = serve("HTTP/1.1 204 None\r\n\r\n".to_string());
        let (old, first) = serve(leads_to(307, &format!("{new}/a")));
        let mut file = tempfile::NamedTempFile::new().unwrap();
        file.write_all(b"the document").unwrap();
        let mut request = Request::get(old, LONG);
        request.method = Method::Post;
        request.file = Some(file.path().to_owned());
        assert!(Agent::new().send(&request).unwrap().is_success());
        for came in [first.join().unwrap(), came.join().unwrap()] {
            let came = came.to_lowercase();
            assert!(came.ends_with("\r\n\r\nthe document"), "{came}");
            assert!(came.contains("content-length: 12\r\n") && !came.contains("accept:"));
        }
        request.file = Some("/nowhere/file".into());
        assert!(Agent::new().send(&request).is_err());
    }

    #[test]
    fn a_body_goes_out_whole() {
        let (address, served) = serve("HTTP/1.1 204 None\r\n\r\n".to_string());
        let mut request = Request::get(address, LONG);
        request.method = Method::Post;
        request
            .headers
            .push(("content-type", "application/json".to_string()));
        request.body = b"{}".to_vec();
        assert!(Agent::new().send(&request).unwrap().is_success());
        let came = served.join().unwrap();
        assert!(
            came.starts_with("POST / HTTP/1.1\r\n") && came.ends_with("\r\n\r\n{}"),
            "{came}"
        );
    }

    #[test]
    fn a_long_body_has_no_limit() {
        for (long_body, arrives) in [(false, false), (true, true)] {
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            let address = format!("http://{}/", listener.local_addr().unwrap());
            let (go_on, goes_on) = std::sync::mpsc::channel::<()>();
            let server = std::thread::spawn(move || {
                let (mut stream, _) = listener.accept().unwrap();
                assert!(stream.read(&mut [0; 4096]).unwrap() > 0);
                stream
                    .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\na")
                    .unwrap();
                let _ = goes_on.recv();
                let _ = stream.write_all(b"b");
            });
            let mut request = Request::get(address, Duration::from_millis(300));
            request.long_body = long_body;
            let mut answer = Agent::new().send(&request).unwrap();
            let mut first = [0];
            answer.body.read_exact(&mut first).unwrap();
            // The second byte comes after the time of the request.
            let second = std::thread::spawn(move || answer.body.read_exact(&mut [0]).is_ok());
            std::thread::sleep(Duration::from_millis(400));
            go_on.send(()).unwrap();
            assert_eq!(second.join().unwrap(), arrives);
            server.join().unwrap();
        }
    }

    #[test]
    fn an_error_has_no_address_and_no_key() {
        let closed = TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap();
        for address in [
            format!("http://{closed}/find"),
            "no address".to_string(),
            "ftp://example.org/find".to_string(),
        ] {
            let mut request = Request::get(address, LONG);
            request.key = Some(Key::Query("apikey", Secret::new("s3cret")));
            let error = Agent::new().send(&request).err().unwrap();
            assert!(
                !error.contains("s3cret") && !error.contains("find"),
                "{error}"
            );
        }
    }

    /// Answers one HTTPS request as `localhost`, with a certificate of an authority of its own. It
    /// returns the address and the file with the authority.
    fn serve_https(directory: &Path) -> (String, PathBuf) {
        let key = rcgen::KeyPair::generate().unwrap();
        let mut authority = rcgen::CertificateParams::default();
        authority.is_ca = rcgen::IsCa::Ca(rcgen::BasicConstraints::Unconstrained);
        let root = authority.self_signed(&key).unwrap();
        let file = directory.join("roots.pem");
        std::fs::write(&file, root.pem()).unwrap();

        let own = rcgen::KeyPair::generate().unwrap();
        let signed = rcgen::CertificateParams::new(vec!["localhost".to_string()])
            .unwrap()
            .signed_by(&own, &rcgen::Issuer::new(authority, key))
            .unwrap();
        let provider = Arc::new(rustls::crypto::aws_lc_rs::default_provider());
        let settings = rustls::ServerConfig::builder_with_provider(provider)
            .with_safe_default_protocol_versions()
            .unwrap()
            .with_no_client_auth()
            .with_single_cert(
                vec![signed.der().clone()],
                rustls::pki_types::PrivateKeyDer::Pkcs8(own.serialize_der().into()),
            )
            .unwrap();
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = format!(
            "https://localhost:{}/",
            listener.local_addr().unwrap().port()
        );
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let session = rustls::ServerConnection::new(Arc::new(settings.clone())).unwrap();
                let mut secure = rustls::StreamOwned::new(session, stream.unwrap());
                // A client that doesn't trust the certificate ends the connection here.
                if secure.read(&mut [0; 4096]).is_ok() {
                    let _ = secure.write_all(b"HTTP/1.1 204 None\r\nConnection: close\r\n\r\n");
                }
            }
        });
        (address, file)
    }

    #[test]
    fn the_file_says_which_authorities_to_trust() {
        let directory = tempfile::tempdir().unwrap();
        let (address, roots) = serve_https(directory.path());
        let request = Request::get(address, LONG);
        assert!(Agent::trusting(&roots).send(&request).unwrap().is_success());
        for other in [
            PathBuf::from("/dev/null"),
            directory.path().join("none.pem"),
        ] {
            assert!(Agent::trusting(&other).send(&request).is_err());
        }
    }

    #[test]
    fn a_variable_can_name_the_file() {
        for (named, path) in [
            (None, ROOTS),
            (Some(""), ROOTS),
            (Some("/own.pem"), "/own.pem"),
        ] {
            assert_eq!(roots_file(named.map(OsString::from)), Path::new(path));
        }
    }

    #[test]
    fn the_program_names_itself() {
        assert!(user_agent().starts_with("library-operator/"));
    }
}
