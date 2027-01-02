//! The client of `notify.sock`, the socket of the agent of this node.

mod conversation;

use std::path::PathBuf;
use std::sync::Arc;

use serde::Serialize;

use crate::edits::{Cursor, Row, Written};
use crate::error::{Cause, Error};
use crate::stop::Until;
use conversation::{Conversation, Line};

/// Asks the agent of the node. Each open request has a connection of its own,
/// and an `Agent` with no open request has none. The agent takes 256
/// connections for each copy, from all programs of the node.
///
/// No request has a deadline of its own. While too few nodes are in reach, or
/// while the agent is away, a call goes on until its [`Until`] ends. When the
/// agent restarts, a call connects again and repeats its request.
#[derive(Clone, Debug)]
pub struct Agent {
    socket: Arc<PathBuf>,
}

/// What the agent says about rows once everything that a wait asked for is
/// safe: those whose edit lost to another node, or that were damaged. Read
/// these rows again, and write your contents again if you still want them.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Doubts {
    pub rows: Vec<Row>,
    /// How many more rows there can be that the agent cannot name.
    pub unnamed: u64,
    /// Whether a damaged row, which nobody can name any more, got the contents
    /// of another node. Only the answer about a write that changed nothing
    /// says so.
    pub replaced: bool,
}

impl Doubts {
    pub fn none(&self) -> bool {
        self.rows.is_empty() && self.unnamed == 0 && !self.replaced
    }
}

#[derive(Serialize)]
struct Wait {
    // A JSON number cannot hold it.
    site: String,
    from: i64,
    through: i64,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
enum Request {
    Wait(Wait),
    CatchUp {},
}

impl Agent {
    /// The agent at this socket, such as `/data/notify.sock`. It does not
    /// connect yet. Linux limits the path to 107 bytes, and with a longer one
    /// every call fails at once.
    pub fn new(socket: impl Into<PathBuf>) -> Self {
        Self {
            socket: Arc::new(socket.into()),
        }
    }

    /// Returns once enough durable nodes have the edits on their disks. How
    /// many are enough is `spec.durable.copies` of the `Database`.
    ///
    /// A refusal with the reason `SiteChanged` means that the agent cannot
    /// tell, because the copy has another site now.
    pub fn wait(&self, written: Written, until: &Until) -> Result<Doubts, Error> {
        let Written {
            site,
            from,
            through,
        } = written;
        let doing = format!("waiting for the edits {from} to {through} of the site {site}");
        let request = Request::Wait(Wait {
            site: site.to_string(),
            from,
            through,
        });
        let line = self.ask(&doing, &request, until, |line| line.durable.is_some())?;
        Ok(Doubts {
            rows: line.overwritten.unwrap_or_default(),
            unnamed: line.unnamed,
            // The agent never says it about the edits of a write.
            replaced: line.replaced && !written.changed(),
        })
    }

    /// Returns once this copy has every edit that was safe on other nodes when
    /// the program asked, or a later edit that replaced it.
    pub fn catch_up(&self, until: &Until) -> Result<(), Error> {
        let doing = "catching up with the other nodes";
        self.ask(doing, &Request::CatchUp {}, until, |line| line.caught_up)?;
        Ok(())
    }

    /// The changes of the copy, whoever makes them.
    pub fn follow(&self) -> Follow {
        Follow {
            conversation: Conversation::new(&self.socket, None),
        }
    }

    fn ask(
        &self,
        doing: &str,
        request: &Request,
        until: &Until,
        answers: impl Fn(&Line) -> bool,
    ) -> Result<Line, Error> {
        let request = serde_json::to_vec(request).expect("a request has only texts and numbers");
        let mut conversation = Conversation::new(&self.socket, Some(request));
        loop {
            let line = conversation
                .next(until)
                .map_err(|cause| Error::from(cause).during(doing))?;
            if answers(&line) {
                return Ok(line);
            }
        }
    }
}

/// One connection that stays open and hears of each change.
#[derive(Debug)]
pub struct Follow {
    conversation: Conversation,
}

impl Follow {
    /// Returns the state of the copy when it connects, and after each change.
    /// When the copy changed several times since the last call, it returns only
    /// the latest state. After a restart of the agent it returns again, also
    /// when nothing changed.
    ///
    /// The state says that there is something to read, and the file can be
    /// ahead of it.
    pub fn next(&mut self, until: &Until) -> Result<Cursor, Error> {
        let mut latest = None;
        loop {
            // Lines that came in meanwhile are older news, all but the last.
            let line = match latest {
                Some(latest) if !self.conversation.holds_line() => return Ok(latest),
                _ => self.conversation.next(until),
            };
            let line = line.map_err(|cause| Error::from(cause).during("following the changes"))?;
            latest = changed(&line)?.or(latest);
        }
    }
}

fn changed(line: &Line) -> Result<Option<Cursor>, Error> {
    let Some(seq) = line.changed else {
        return Ok(None);
    };
    let site = line.site.parse().map_err(|_| {
        Cause::Line(format!(
            "the agent named the site {:?}, which is no number",
            line.site
        ))
    })?;
    Ok(Some(Cursor { site, seq }))
}
