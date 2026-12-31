use std::sync::Arc;

use http::header::CONTENT_TYPE;
use tokio::io::{AsyncReadExt, AsyncWriteExt, duplex};

use super::*;
use crate::feeds::http::{Dialing, Stream as Connection};

/// The programs that the screen's requests reach, which all give the same answer.
pub(in crate::control) fn programs(answer: &'static str) -> Client {
    Client::new(Arc::new(move |_| {
        let (client, mut server) = duplex(1 << 16);
        tokio::spawn(async move {
            let mut head = [0; 1024];
            let _ = server.read(&mut head).await;
            let _ = server.write_all(answer.as_bytes()).await;
        });
        Box::pin(async move { Ok(Box::new(client) as Box<dyn Connection>) }) as Dialing
    }))
}

fn served(answer: &'static str) -> Served {
    let served = Served::new(programs(answer));
    let layers = [("l1-4".to_owned(), "l1".to_owned())].into();
    served.waves.show("10.0.0.9:8080".into(), layers);
    served
}

async fn get(served: &Served, path: &str) -> (u16, String, String) {
    let request = Request::get(path).body(()).unwrap();
    let answer = served.answer_one(&request).await;
    let kind = answer.headers().get(CONTENT_TYPE);
    let kind = kind.map_or("", |kind| kind.to_str().unwrap()).to_owned();
    let status = answer.status().as_u16();
    let body = answer.into_body().collect().await.unwrap().to_bytes();
    (status, kind, String::from_utf8(body.into()).unwrap())
}

/// The screen reads a wave by its lines.
#[tokio::test(start_paused = true)]
async fn each_part_of_a_wave_is_a_line() {
    let served =
        served("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n{\"at\":0}\n{\"at\":1}\n{\"at\":2}\n");
    let (status, kind, text) = get(&served, "/waves?wave=l1-4&from=0&step=1500&count=3").await;
    assert_eq!((status, &*kind), (200, "application/x-ndjson"));
    assert_eq!(text, "{\"at\":0}\n{\"at\":1}\n{\"at\":2}\n");
}

/// A person reads these with curl, in a browser too.
#[tokio::test(start_paused = true)]
async fn a_short_answer_is_text() {
    let served = served("HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\nstep is wrong\n");
    for (path, status, text) in [
        ("/nothing", 404, "404 page not found\n"),
        ("/overview", 404, "404 page not found\n"),
        ("/waves?wave=other", 404, "404 page not found\n"),
        ("/waves?wave=l1-4", 400, "step is wrong\n"),
    ] {
        let kind = "text/plain; charset=utf-8".to_owned();
        assert_eq!(get(&served, path).await, (status, kind, text.to_owned()));
    }
}

#[tokio::test(start_paused = true)]
async fn only_get() {
    let request = Request::post("/screen").body(()).unwrap();
    let answer = served("").answer_one(&request).await;
    assert_eq!(answer.status(), StatusCode::METHOD_NOT_ALLOWED);
    assert_eq!(answer.headers()[header::ALLOW], "GET");
    assert!(answer.headers().get(CONTENT_TYPE).is_none());
}
