//! Single requests to the API server.

use super::Failure;
use super::failure::causes;
use crate::decoding;
use http::{Method, Request};
use http_body_util::BodyExt;
use kube::client::Body;
use recording::Object;
use serde::Serialize;
use serde::de::DeserializeOwned;
use serde_json::Value;
use std::time::Duration;
use tokio::time::{Instant, sleep, timeout};
use tower::{BoxError, Service};

/// How long a request takes at most, unless [`Cluster::limited`] says something else.
const USUAL_LIMIT: Duration = Duration::from_secs(30);

/// How long the API server can take until its answer begins.
const ANSWER_LIMIT: Duration = Duration::from_secs(10);

/// How long a request waits at most, over all its answers with a 429. While the API server
/// sets up the storage of a CRD that has just come, it answers so for a second or two, and
/// it has carried out nothing then.
const MOST_THROTTLED: Duration = Duration::from_secs(10);

/// The API server. Clones share their connections.
///
/// A request goes out once. Only a 429 is sent again, after the time that it names, as the
/// operator's client does. A 503 or a lost answer goes back to the caller, because a key
/// press acts at once or never, and because the API server can have carried out the write.
#[derive(Clone)]
pub struct Cluster {
    requests: kube::Client,
    /// A connection of their own, so that pings can find out that it is dead.
    watches: kube::Client,
    limit: Duration,
}

impl Cluster {
    /// The API server behind `service`, for requests and for watches. It has to be called
    /// in a tokio runtime.
    pub fn over<S, B>(service: S) -> Self
    where
        S: Service<Request<Body>, Response = http::Response<B>> + Clone + Send + 'static,
        S::Future: Send + 'static,
        S::Error: Into<BoxError>,
        B: http_body::Body<Data = bytes::Bytes> + Send + 'static,
        B::Error: Into<BoxError>,
    {
        Self::of(
            kube::Client::new(service.clone(), ""),
            kube::Client::new(service, ""),
        )
    }

    pub(super) fn of(requests: kube::Client, watches: kube::Client) -> Self {
        Self {
            requests,
            watches,
            limit: USUAL_LIMIT,
        }
    }

    /// The same API server, with another limit for each request.
    #[must_use]
    pub fn limited(&self, limit: Duration) -> Self {
        Self {
            limit,
            ..self.clone()
        }
    }

    pub(super) fn watches(&self) -> &kube::Client {
        &self.watches
    }

    /// Reads one object.
    pub async fn get<T: Object + DeserializeOwned>(
        &self,
        namespace: &str,
        name: &str,
    ) -> Result<T, Failure> {
        self.request(Method::GET, &T::path(namespace, name), None)
            .await
    }

    /// Reads every object of a namespace. One object that the program can't read fails the
    /// list as a whole, as in Go, because a caller could take a missing object for a free
    /// name. A [`super::Watch`] has the others.
    pub async fn list<T: Object + DeserializeOwned>(
        &self,
        namespace: &str,
    ) -> Result<Vec<T>, Failure> {
        #[derive(serde::Deserialize)]
        struct List<T> {
            items: Vec<T>,
        }
        let list: List<T> = self
            .request(Method::GET, &T::collection(namespace), None)
            .await?;
        Ok(list.items)
    }

    /// Creates an object, and returns it as the API server stored it. A
    /// [`Failure::conflict`] means that the name is taken.
    pub async fn create<T: Object + Serialize + DeserializeOwned>(
        &self,
        namespace: &str,
        object: &T,
        manager: &str,
    ) -> Result<T, Failure> {
        let path = format!("{}?fieldManager={manager}", T::collection(namespace));
        let body = serde_json::to_vec(object).map_err(|error| {
            Failure::unanswered("POST", format!("encoding the object: {error}"))
        })?;
        self.request(Method::POST, &path, Some(("application/json", body)))
            .await
    }

    /// Sends a merge patch of an object, and returns the object as it is then. With a
    /// `metadata.resourceVersion` or a `metadata.uid` in it, the API server refuses the
    /// patch with a [`Failure::conflict`] when the object has another one.
    pub async fn patch<T: Object + DeserializeOwned>(
        &self,
        namespace: &str,
        name: &str,
        patch: &Value,
        manager: &str,
    ) -> Result<T, Failure> {
        let path = format!("{}?fieldManager={manager}", T::path(namespace, name));
        self.merge(&path, patch).await
    }

    /// The same for the status.
    pub async fn patch_status<T: Object + DeserializeOwned>(
        &self,
        namespace: &str,
        name: &str,
        patch: &Value,
        manager: &str,
    ) -> Result<T, Failure> {
        let path = format!("{}/status?fieldManager={manager}", T::path(namespace, name));
        self.merge(&path, patch).await
    }

    async fn merge<T: DeserializeOwned>(&self, path: &str, patch: &Value) -> Result<T, Failure> {
        let body = patch.to_string().into_bytes();
        self.request(
            Method::PATCH,
            path,
            Some(("application/merge-patch+json", body)),
        )
        .await
    }

    /// Sends a request, and reads the answer as JSON.
    pub async fn request<T: DeserializeOwned>(
        &self,
        method: Method,
        path: &str,
        body: Option<(&str, Vec<u8>)>,
    ) -> Result<T, Failure> {
        let name = format!("{method} {path}");
        let mut waited = Duration::ZERO;
        loop {
            let once = self.send(&name, method.clone(), path, body.clone());
            let answer = timeout(self.limit, once).await.unwrap_or_else(|_| {
                let limit = self.limit.as_secs_f64();
                Err(Failure::unanswered(
                    &name,
                    format!("no answer within {limit} s"),
                ))
            });
            let wait = match &answer {
                Err(failure) => failure.retry_after(),
                Ok(_) => None,
            };
            match wait {
                Some(wait) if waited + wait <= MOST_THROTTLED => {
                    waited += wait;
                    sleep(wait).await;
                }
                _ => {
                    let (status, body) = answer?;
                    return decoding::from_slice(&body)
                        .map_err(|error| Failure::unreadable(&name, status, &error));
                }
            }
        }
    }

    async fn send(
        &self,
        name: &str,
        method: Method,
        path: &str,
        body: Option<(&str, Vec<u8>)>,
    ) -> Result<(u16, Vec<u8>), Failure> {
        let mut request = Request::builder()
            .method(method)
            .uri(path)
            .header(http::header::ACCEPT, "application/json");
        let mut content = Body::empty();
        if let Some((kind, bytes)) = body {
            request = request.header(http::header::CONTENT_TYPE, kind);
            content = bytes.into();
        }
        let request = request
            .body(content)
            .map_err(|error| Failure::unanswered(name, error))?;
        let began = Instant::now();
        let answer = timeout(ANSWER_LIMIT, self.requests.send(request))
            .await
            .map_err(|_| {
                let waited = began.elapsed().as_secs();
                Failure::unanswered(name, format!("no answer within {waited} s"))
            })?
            .map_err(|error| Failure::unanswered(name, causes(&error)))?;
        let (parts, body) = answer.into_parts();
        let body = body
            .collect()
            .await
            .map_err(|error| Failure::unreadable(name, parts.status.as_u16(), &causes(&error)))?
            .to_bytes();
        if parts.status.is_success() {
            return Ok((parts.status.as_u16(), body.to_vec()));
        }
        let after = parts
            .headers
            .get(http::header::RETRY_AFTER)
            .and_then(|value| value.to_str().ok());
        Err(Failure::answered(name, parts.status.as_u16(), after, &body))
    }
}
