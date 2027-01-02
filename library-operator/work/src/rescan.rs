//! The request for a rescan, which brings the files and the attempts of a pod into the catalog
//! within seconds. A pod has no copy of the catalog, so it writes no row itself.

use std::time::Duration;

/// How long a request may take. The operator answers at once and creates the Job later.
const TIME: Duration = Duration::from_secs(10);

/// The most of an answer that a log line gets.
const ANSWER: u64 = 4096;

#[derive(Debug, PartialEq, Eq)]
pub enum Failed {
    /// The operator answered with a status that is no success.
    Refused(String),
    /// There was no answer.
    Unanswered(String),
}

/// Asks the operator to scan the folder of a title, which is relative to the root. The payload
/// has the form that the operator also takes from Jellyfin.
pub fn ask(webhook: &str, folder: &str) -> Result<(), Failed> {
    let unanswered = |error: ureq::Error| Failed::Unanswered(error.to_string());
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .http_status_as_error(false)
        .timeout_global(Some(TIME))
        .build()
        .into();
    let body = serde_json::json!({ "path": folder }).to_string();
    let mut answer = agent
        .post(webhook)
        .header("Content-Type", "application/json")
        .send(body)
        .map_err(unanswered)?;
    let status = answer.status();
    if status.is_success() {
        return Ok(());
    }
    let text = answer
        .body_mut()
        .with_config()
        .limit(ANSWER)
        .read_to_string();
    Err(Failed::Refused(
        format!("{status} {}", text.unwrap_or_default().trim())
            .trim_end()
            .into(),
    ))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read, Write};
    use std::net::TcpListener;
    use std::thread;

    /// An operator that takes one request, and returns what it read.
    fn operator(answer: &'static str) -> (String, thread::JoinHandle<String>) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = format!(
            "http://{}/webhooks/house/movies",
            listener.local_addr().unwrap()
        );
        let served = thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut reader = BufReader::new(stream.try_clone().unwrap());
            let (mut head, mut length) = (String::new(), 0);
            while !head.ends_with("\r\n\r\n") {
                let start = head.len();
                reader.read_line(&mut head).unwrap();
                let line = head[start..].to_lowercase();
                if let Some(value) = line.strip_prefix("content-length:") {
                    length = value.trim().parse().unwrap();
                }
            }
            let mut body = vec![0; length];
            reader.read_exact(&mut body).unwrap();
            stream.write_all(answer.as_bytes()).unwrap();
            format!(
                "{}|{}",
                head.lines().next().unwrap(),
                String::from_utf8(body).unwrap()
            )
        });
        (address, served)
    }

    #[test]
    fn a_rescan_names_the_folder_of_the_title() {
        let (address, served) = operator("HTTP/1.1 202 Accepted\r\ncontent-length: 0\r\n\r\n");

        ask(&address, "One \"2\" (2001)").unwrap();

        assert_eq!(
            served.join().unwrap(),
            r#"POST /webhooks/house/movies HTTP/1.1|{"path":"One \"2\" (2001)"}"#
        );
    }

    #[test]
    fn a_refusal_has_the_status_and_the_words_of_the_operator() {
        let (address, served) =
            operator("HTTP/1.1 404 Not Found\r\ncontent-length: 11\r\n\r\nno library\n");

        let failed = ask(&address, "One (2001)").unwrap_err();

        assert_eq!(failed, Failed::Refused("404 Not Found no library".into()));
        served.join().unwrap();
    }

    #[test]
    fn an_operator_that_is_gone_is_no_answer() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = format!("http://{}/", listener.local_addr().unwrap());
        drop(listener);

        assert!(matches!(
            ask(&address, "One (2001)"),
            Err(Failed::Unanswered(_))
        ));
    }
}
