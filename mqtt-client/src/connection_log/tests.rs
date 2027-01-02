use super::*;

/// A broker that is down fails each attempt for the same reason, and the
/// log has one line for it and not one at each retry. The log has a line
/// when a session ends, when the reason changes, and when the client
/// connects again after a failure, as the Go clients of the bus do.
#[test]
fn the_connection_log_writes_a_line_only_when_the_state_changes() {
    #[derive(Debug)]
    enum Step {
        Connected,
        Failed(&'static str),
    }
    let cases: &[(&str, &[Step], &[&str])] = &[
        ("a first connect", &[Step::Connected], &[]),
        (
            "a broker that stays silent",
            &[
                Step::Failed("Network timeout"),
                Step::Failed("Network timeout"),
                Step::Failed("Network timeout"),
            ],
            &["the client cannot connect to the broker, and tries again: Network timeout"],
        ),
        (
            "a reason that changes",
            &[
                Step::Failed("Network timeout"),
                Step::Failed("I/O: Connection refused (os error 111)"),
            ],
            &[
                "the client cannot connect to the broker, and tries again: Network timeout",
                "the client cannot connect to the broker, and tries again: I/O: Connection refused (os error 111)",
            ],
        ),
        (
            "a session that ends, and attempts that fail for its reason",
            &[
                Step::Connected,
                Step::Failed("Network timeout"),
                Step::Failed("Network timeout"),
                Step::Connected,
            ],
            &[
                "the connection to the broker ended, and the client connects again: Network timeout",
                "the client connected to the broker again",
            ],
        ),
        (
            "a session that ends, and attempts that fail for another reason",
            &[
                Step::Connected,
                Step::Failed("Connection closed by peer abruptly"),
                Step::Failed("Network timeout"),
            ],
            &[
                "the connection to the broker ended, and the client connects again: Connection closed by peer abruptly",
                "the client cannot connect to the broker, and tries again: Network timeout",
            ],
        ),
    ];
    for (name, steps, want) in cases {
        let mut log = ConnectionLog::default();
        let lines: Vec<String> = steps
            .iter()
            .filter_map(|step| match step {
                Step::Connected => log.connected(),
                Step::Failed(reason) => log.failed(reason),
            })
            .collect();
        assert_eq!(lines, *want, "{name}");
    }
}
