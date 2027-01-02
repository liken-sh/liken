//! A fake of the agent on notify.sock, with as many other nodes as a wait
//! needs. It answers each request at once. The real agent does not promise
//! that, so test a program also with [`Agent::hold`], [`Agent::change_site`],
//! [`Agent::overwrite`], [`Agent::doubt`], and [`Agent::stop`].
//!
//! The fake of Go programs is `notify/notifytest`. Both run the recorded
//! conversations in `testdata/`, and give the same lines.

use std::fs;
use std::io::{BufRead, BufReader, ErrorKind, Write};
use std::net::Shutdown;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::thread::{self, JoinHandle};
use std::time::Duration;

use rusqlite::Connection;

use crate::lines::{self, Lost, Request, Row, Wait};

// It needs more bits than a JSON number has.
const FIRST_SITE: i64 = 5_077_331_094_372_291_473;

// How long a test waits for something that has to happen.
const PATIENCE: Duration = Duration::from_secs(20);

/// The agent of one copy.
#[derive(Debug)]
pub struct Agent {
    socket: PathBuf,
    shared: Arc<Shared>,
    listening: Mutex<Option<JoinHandle<()>>>,
}

#[derive(Debug)]
struct Shared {
    state: Mutex<State>,
    moved: Condvar,
}

#[derive(Debug)]
struct State {
    copy: Copy,
    told: (i64, i64), // the last site and counter that the programs heard of
    stopped: bool,
    held: bool,
    lost: Vec<(i64, i64, Option<Row>)>, // the site, the counter, and the row
    doubts: Vec<Option<Row>>,
    settled: i64, // the counter at which doubtful rows were replaced last
    clients: Vec<(u64, UnixStream)>,
    open: Vec<Open>, // the oldest first
    numbers: u64,
    waits: usize,
}

#[derive(Debug)]
enum Copy {
    Memory(i64, i64),
    File(Connection),
}

// A request that has no answer yet.
#[derive(Debug)]
struct Open {
    client: u64,
    id: String,
    // None is a request to catch up.
    edits: Option<(i64, i64, i64)>,
}

impl Agent {
    /// The agent of an empty copy that is only in memory.
    pub fn alone(socket: &Path) -> Self {
        Self::new(socket, Copy::Memory(FIRST_SITE, 0))
    }

    pub(crate) fn of_file(socket: &Path, file: &Path) -> Self {
        let connection = Connection::open(file).expect("the copy opens");
        connection
            .busy_timeout(PATIENCE)
            .expect("SQLite takes a timeout");
        Self::new(socket, Copy::File(connection))
    }

    fn new(socket: &Path, copy: Copy) -> Self {
        let told = copy.now();
        let state = State {
            copy,
            told,
            stopped: true,
            held: false,
            lost: Vec::new(),
            doubts: Vec::new(),
            settled: 0,
            clients: Vec::new(),
            open: Vec::new(),
            numbers: 0,
            waits: 0,
        };
        let agent = Self {
            socket: socket.to_owned(),
            shared: Arc::new(Shared {
                state: Mutex::new(state),
                moved: Condvar::new(),
            }),
            listening: Mutex::default(),
        };
        agent.start();
        agent
    }

    /// Tells the programs the state of the copy. The fake does not see when a
    /// program writes the file, so the test calls this after a write.
    pub fn changed(&self) {
        self.shared.change(|_| {});
    }

    /// Counts edits of that many rows, without a change of a row.
    pub fn commit(&self, rows: i64) {
        self.shared.change(|state| state.copy.add(0, rows));
    }

    /// Gives the copy another site, as a repair of its file does. Every open
    /// wait ends with `SiteChanged`.
    pub fn change_site(&self) {
        self.shared.change(|state| state.copy.add(1, 0));
    }

    /// Lets the edit with this counter lose to an edit of another node. Every
    /// later answer about it names the row. Without a table, the agent cannot
    /// name the row, and only counts it.
    pub fn overwrite(&self, seq: i64, table: &str, key: &[&str]) {
        self.shared.change(|state| {
            let (site, _) = state.copy.now();
            state.lost.push((site, seq, row(table, key)));
            state.copy.add(0, 1);
        });
    }

    /// Damages this row and repairs the copy, which gets another site. Until
    /// [`Agent::settle`], a wait for everything names the row. Without a table,
    /// the agent cannot name it.
    pub fn doubt(&self, table: &str, key: &[&str]) {
        self.shared.change(|state| {
            state.doubts.push(row(table, key));
            state.settled = 0;
            state.copy.add(1, 0);
        });
    }

    /// Replaces each row of [`Agent::doubt`] with the contents of another node.
    /// A wait for everything that the program read before that says so.
    pub fn settle(&self) {
        self.shared.change(|state| {
            let replaced = std::mem::take(&mut state.doubts).len();
            state.copy.add(0, i64::try_from(replaced).unwrap_or(0));
            state.settled = state.copy.now().1;
        });
    }

    /// Takes the other nodes out of reach. Requests stay open until
    /// [`Agent::release`].
    pub fn hold(&self) {
        self.shared.lock().held = true;
    }

    pub fn release(&self) {
        let mut state = self.shared.lock();
        state.held = false;
        state.answer_open();
        self.shared.moved.notify_all();
    }

    /// Ends every connection and listens no more, as the end of the agent does.
    pub fn stop(&self) {
        let mut state = self.shared.lock();
        state.stopped = true;
        for (_, client) in &state.clients {
            let _ = client.shutdown(Shutdown::Both);
        }
        state.clients.clear();
        state.open.clear();
        drop(state);
        // The listener waits for one more connection, and then it sees the stop.
        // Without its socket nobody can wake it, and it ends with the process.
        let woken = UnixStream::connect(&self.socket).is_ok();
        let listening = self.listening().take();
        if let Some(thread) = listening.filter(|_| woken) {
            let _ = thread.join();
        }
        let _ = fs::remove_file(&self.socket);
    }

    /// Accepts connections again after [`Agent::stop`].
    pub fn start(&self) {
        let listener = UnixListener::bind(&self.socket).expect("the path of the socket is free");
        self.shared.lock().stopped = false;
        let shared = Arc::clone(&self.shared);
        *self.listening() = Some(thread::spawn(move || listen(&listener, &shared)));
    }

    /// How many requests have no answer yet, and a program that still waits.
    pub fn open(&self) -> usize {
        self.shared.lock().open.len()
    }

    /// Returns once that many requests are open. The test fails when that does
    /// not happen.
    pub fn until_open(&self, requests: usize) {
        self.until("open requests", |state| state.open.len() == requests);
    }

    /// Returns once that many programs are connected.
    pub fn until_connected(&self, programs: usize) {
        self.until("connections", |state| state.clients.len() == programs);
    }

    /// How many waits there have been.
    pub fn waits(&self) -> usize {
        self.shared.lock().waits
    }

    fn until(&self, what: &str, reached: impl Fn(&State) -> bool) {
        let (_state, late) = self
            .shared
            .moved
            .wait_timeout_while(self.shared.lock(), PATIENCE, |state| !reached(state))
            .unwrap_or_else(PoisonError::into_inner);
        assert!(
            !late.timed_out(),
            "the fake agent never had the {what} that the test wants"
        );
    }

    fn listening(&self) -> MutexGuard<'_, Option<JoinHandle<()>>> {
        self.listening
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
    }
}

impl Drop for Agent {
    fn drop(&mut self) {
        self.stop();
    }
}

fn row(table: &str, key: &[&str]) -> Option<Row> {
    (!table.is_empty()).then(|| Row {
        table: table.to_owned(),
        key: key.iter().map(|part| (*part).to_owned()).collect(),
    })
}

impl Copy {
    fn now(&self) -> (i64, i64) {
        match self {
            Copy::Memory(site, seq) => (*site, *seq),
            Copy::File(connection) => connection
                .query_row("SELECT site, seq FROM liken_state", [], |row| {
                    Ok((row.get(0)?, row.get(1)?))
                })
                .expect("a copy has its state"),
        }
    }

    fn add(&mut self, sites: i64, edits: i64) {
        match self {
            Copy::Memory(site, seq) => {
                *site += sites;
                *seq += edits;
            }
            Copy::File(connection) => {
                connection
                    .execute(
                        "UPDATE liken_state SET site = site + ?1, seq = seq + ?2",
                        [sites, edits],
                    )
                    .expect("a copy has its state");
            }
        }
    }
}

impl Shared {
    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn change(&self, change: impl FnOnce(&mut State)) {
        let mut state = self.lock();
        change(&mut state);
        state.announce();
        self.moved.notify_all();
    }
}

fn listen(listener: &UnixListener, shared: &Arc<Shared>) {
    for stream in listener.incoming() {
        let Ok(stream) = stream else { return };
        let mut state = shared.lock();
        if state.stopped {
            return;
        }
        let Ok(reading) = stream.try_clone() else {
            return;
        };
        state.numbers += 1;
        let number = state.numbers;
        let (site, seq) = state.copy.now();
        state.clients.push((number, stream));
        state.tell(number, &lines::changed(site, seq));
        shared.moved.notify_all();
        let shared = Arc::clone(shared);
        thread::spawn(move || serve(number, reading, &shared));
    }
}

// Reads the requests of one program until it leaves or breaks a rule.
fn serve(number: u64, stream: UnixStream, shared: &Shared) {
    let mut lines = BufReader::new(stream);
    let mut line = String::new();
    loop {
        line.clear();
        let read = lines.read_line(&mut line);
        let mut state = shared.lock();
        let goes_on = match read {
            Ok(0) => false,
            Ok(_) => state.take(number, &line),
            Err(error) => error.kind() == ErrorKind::Interrupted,
        };
        if !goes_on {
            state.forget(number);
        }
        shared.moved.notify_all();
        if !goes_on {
            return;
        }
    }
}

impl State {
    fn tell(&self, number: u64, line: &str) {
        if let Some((_, client)) = self.clients.iter().find(|(held, _)| *held == number) {
            // A program that left gets nothing.
            let _ = (&*client).write_all(line.as_bytes());
        }
    }

    fn forget(&mut self, number: u64) {
        for (_, client) in self.clients.iter().filter(|(held, _)| *held == number) {
            let _ = client.shutdown(Shutdown::Both);
        }
        self.clients.retain(|(held, _)| *held != number);
        self.open.retain(|open| open.client != number);
    }

    fn announce(&mut self) {
        let now = self.copy.now();
        let another = now.0 != self.told.0;
        self.told = now;
        for (number, _) in &self.clients {
            self.tell(*number, &lines::changed(now.0, now.1));
        }
        if another {
            let (ended, open) = std::mem::take(&mut self.open)
                .into_iter()
                .partition(|open| open.edits.is_some());
            self.open = open;
            let ended: Vec<Open> = ended;
            for open in ended {
                let (site, _, through) = open.edits.unwrap_or_default();
                self.tell(open.client, &site_changed(&open.id, site, now.0, through));
            }
        }
    }

    // Takes one request, and answers whether the connection goes on.
    fn take(&mut self, number: u64, line: &str) -> bool {
        let request: Request = match serde_json::from_str(line) {
            Ok(request) => request,
            Err(error) => {
                let message = format!("The request is not valid JSON: {error}");
                self.tell(number, &lines::failure("", "InvalidRequest", &message, 0));
                return false;
            }
        };
        let id = request.id;
        let edits = match (request.wait, request.catch_up) {
            (Some(wait), _) => {
                self.waits += 1;
                match self.named(&id, &wait) {
                    Ok(edits) => Some(edits),
                    Err(refusal) => {
                        self.tell(number, &refusal);
                        return true;
                    }
                }
            }
            (None, Some(_)) => None,
            (None, None) => {
                let message = "Send one of wait, ready, catchUp, and seal";
                self.tell(number, &lines::failure(&id, "InvalidRequest", message, 0));
                return false;
            }
        };
        self.open.push(Open {
            client: number,
            id,
            edits,
        });
        self.answer_open();
        true
    }

    // The edits of a wait, or why this copy cannot do it.
    fn named(&self, id: &str, wait: &Wait) -> Result<(i64, i64, i64), String> {
        let Wait {
            site,
            from,
            through,
        } = wait;
        let (now, seq) = self.copy.now();
        let Ok(site) = site.parse::<i64>() else {
            let message = "wait.site is the site of liken_state as a string";
            return Err(lines::failure(id, "InvalidRequest", message, *through));
        };
        if site != now {
            return Err(site_changed(id, site, now, *through));
        }
        if *from < 0 || from > through || *through > seq {
            let message = format!(
                "waiting for the changes {from} to {through}: want two values of the change \
                 counter, the smaller one first and none over {seq}"
            );
            return Err(lines::failure(id, "InvalidRequest", &message, *through));
        }
        Ok((site, *from, *through))
    }

    fn answer_open(&mut self) {
        if self.held {
            return;
        }
        for open in std::mem::take(&mut self.open) {
            let line = match open.edits {
                Some(edits) => lines::durable(&open.id, edits.2, self.lost(edits)),
                None => lines::caught_up(&open.id),
            };
            self.tell(open.client, &line);
        }
    }

    // Each row of the edits that lost, once, and a count of those without a
    // name. A wait with no edits is one for everything, and has the doubtful
    // rows.
    fn lost(&self, (site, from, through): (i64, i64, i64)) -> Lost {
        let everything = from == through;
        let rows: Vec<&Option<Row>> = if everything {
            self.doubts.iter().collect()
        } else {
            let asked = |(of, seq, _): &&(i64, i64, Option<Row>)| {
                *of == site && (from + 1..=through).contains(seq)
            };
            self.lost
                .iter()
                .filter(asked)
                .map(|(_, _, row)| row)
                .collect()
        };
        let mut lost = Lost {
            replaced: everything && through < self.settled,
            ..Lost::default()
        };
        for row in rows {
            match row {
                None => lost.unnamed += 1,
                Some(row) if !lost.rows.contains(row) => lost.rows.push(row.clone()),
                Some(_) => {}
            }
        }
        lost
    }
}

fn site_changed(id: &str, site: i64, now: i64, through: i64) -> String {
    let message =
        format!("waiting for changes of the site {site}: the copy has another site, {now}");
    lines::failure(id, "SiteChanged", &message, through)
}
