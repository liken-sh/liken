use std::sync::Mutex;

use tokio::io::{AsyncReadExt, AsyncWriteExt, duplex};
use tokio::time::sleep;

use super::*;
use crate::feeds::http::{Dialing, Stream};

/// What the player answers: each text after its time. A connection stays open after the last
/// one, and an empty text ends it.
type Answer = &'static [(u64, &'static str)];

/// Returns waves of a player that gives every request the same answer, and what it was asked.
fn waves(answer: Answer) -> (Waves, Arc<Mutex<Vec<String>>>) {
    let asked = Arc::new(Mutex::new(vec![]));
    let dial = {
        let asked = asked.clone();
        move |_| {
            let (client, mut server) = duplex(1 << 16);
            let asked = asked.clone();
            tokio::spawn(async move {
                let mut head = [0; 1024];
                let length = server.read(&mut head).await.unwrap();
                let head = String::from_utf8_lossy(&head[..length]).into_owned();
                asked
                    .lock()
                    .unwrap()
                    .push(head.lines().next().unwrap().to_owned());
                for (after, text) in answer {
                    sleep(Duration::from_secs(*after)).await;
                    if text.is_empty() {
                        return;
                    }
                    // The client can be gone, which is up to it.
                    let _ = server.write_all(text.as_bytes()).await;
                }
                while server.read_u8().await.is_ok() {}
            });
            Box::pin(async move { Ok(Box::new(client) as Box<dyn Stream>) }) as Dialing
        }
    };
    let waves = Waves::new(Client::new(Arc::new(dial)));
    waves.show(
        "10.0.0.9:8080".into(),
        [("l1-4".into(), "l1".into())].into(),
    );
    (waves, asked)
}

fn wave() -> Asked {
    Asked {
        wave: "l1-4".into(),
        from: "-4800".into(),
        step: "1500".into(),
        count: "1920".into(),
    }
}

/// Reads a wave to its end. Returns each line with the second in which it came.
async fn read(mut wave: Wave) -> (Vec<(u64, String)>, Result<(), Cut>) {
    let began = Instant::now();
    let mut lines = vec![];
    loop {
        match wave.next().await {
            Ok(Some(line)) => {
                let line = String::from_utf8(line.to_vec()).unwrap();
                lines.push((began.elapsed().as_secs(), line));
            }
            Ok(None) => return (lines, Ok(())),
            Err(cut) => return (lines, Err(cut)),
        }
    }
}

const OK: &str = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n";

#[tokio::test(start_paused = true)]
async fn each_line_of_a_wave_arrives_at_once() {
    let (waves, asked) = waves(&[
        (0, OK),
        (0, "3\r\n{}\n\r\n"),
        (10, "4\r\n[1]\n\r\n"),
        (20, "4\r\n[2]\n\r\n0\r\n\r\n"),
    ]);
    let (lines, end) = read(waves.ask(&wave()).await.unwrap()).await;
    let want = [(0, "{}"), (10, "[1]"), (30, "[2]")].map(|(at, line)| (at, line.to_owned()));
    assert_eq!((lines, end), (want.into(), Ok(())));
    let query = "GET /waves?count=1920&from=-4800&layer=l1&step=1500 HTTP/1.1";
    assert_eq!(*asked.lock().unwrap(), [query]);
}

/// The screen must not take a part of a wave for the whole one.
#[tokio::test(start_paused = true)]
async fn a_wave_that_was_cut() {
    let cases: [(&str, Answer, u64); 3] = [
        (
            "the player is gone",
            &[(0, OK), (0, "6\r\n{}\n{\"l\r\n"), (1, "")],
            1,
        ),
        ("the player hangs", &[(0, OK), (0, "6\r\n{}\n{\"l\r\n")], 30),
        (
            "the last line has no end",
            &[(0, OK), (0, "6\r\n{}\n{\"l\r\n0\r\n\r\n")],
            0,
        ),
    ];
    for (name, answer, seconds) in cases {
        let (waves, _) = waves(answer);
        let began = Instant::now();
        let (lines, end) = read(waves.ask(&wave()).await.unwrap()).await;
        assert_eq!(
            (lines, end),
            (vec![(0, "{}".to_owned())], Err(Cut)),
            "{name}"
        );
        assert_eq!(began.elapsed().as_secs(), seconds, "{name}");
    }
}

async fn refusal(waves: &Waves, asked: &Asked) -> (u16, String) {
    let refusal = waves.ask(asked).await.map(|_| ()).unwrap_err();
    let text = String::from_utf8(refusal.text).unwrap();
    (refusal.status.as_u16(), text)
}

#[tokio::test(start_paused = true)]
async fn the_status_of_a_refusal() {
    let cases: [(&str, Answer, (u16, &str)); 5] = [
        (
            "a step that is too short",
            &[(
                0,
                "HTTP/1.1 400 Bad Request\r\nContent-Length: 6\r\n\r\nshort\n",
            )],
            (400, "short\n"),
        ),
        (
            "a layer that the player hasn't loaded yet",
            &[(0, "HTTP/1.1 404 Not Found\r\nContent-Length: 3\r\n\r\nno\n")],
            (503, "no\n"),
        ),
        (
            "a fault of the player",
            &[(
                0,
                "HTTP/1.1 500 Internal Server Error\r\nContent-Length: 0\r\n\r\n",
            )],
            (503, ""),
        ),
        (
            "a player that is gone",
            &[(0, "")],
            (503, "the player doesn't answer: EOF\n"),
        ),
        (
            "a player that hangs",
            &[],
            (
                503,
                "the player doesn't answer: timeout awaiting response headers\n",
            ),
        ),
    ];
    for (name, answer, (status, text)) in cases {
        let (waves, _) = waves(answer);
        let want = (status, text.to_owned());
        assert_eq!(refusal(&waves, &wave()).await, want, "{name}");
    }
}

#[tokio::test(start_paused = true)]
async fn a_wave_that_no_row_names() {
    let (waves, _) = waves(&[]);
    let before = Asked {
        wave: "l1-3".into(),
        ..wave()
    };
    let not_found = (404, "404 page not found\n".to_owned());
    assert_eq!(refusal(&waves, &before).await, not_found);
    assert_eq!(refusal(&waves, &Asked::default()).await, not_found);
    waves.show(String::new(), [("l1-4".into(), "l1".into())].into());
    let no_player = (503, "the song has no player\n".to_owned());
    assert_eq!(refusal(&waves, &wave()).await, no_player);
}

#[tokio::test(start_paused = true)]
async fn four_waves_at_the_same_time_until_the_screen_leaves() {
    let (waves, _) = waves(&[(0, OK), (0, "3\r\n{}\n\r\n")]);
    let mut open = vec![];
    for _ in 0..AT_ONCE {
        open.push(waves.ask(&wave()).await.unwrap());
    }
    let too_many = (503, "too many waves at the same time\n".to_owned());
    assert_eq!(refusal(&waves, &wave()).await, too_many);
    open.clear();
    assert!(waves.ask(&wave()).await.is_ok());
}
