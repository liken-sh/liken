mod typing;

use std::pin::Pin;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Mutex, MutexGuard};
use std::task::Context;

use tokio::io::{AsyncWriteExt, DuplexStream, ReadBuf, duplex};
use tokio::task::JoinHandle;

use super::node::has;
use super::*;
use crate::keys::{
    BACKSPACE, KeyPress, LEFT_SHIFT, LETTERS, N, NextField, RIGHT, RIGHT_SHIFT, SPACE_BAR,
};
use crate::now::Clock;
use crate::time::{Span, Time};

const ENTER: u16 = 28;
const F: u16 = 33;
const Q: u16 = 16;
const DOWN: u16 = 108;

/// Returns the bytes of the kernel's `struct input_event`.
fn record(kind: u16, code: u16, value: i32) -> Vec<u8> {
    let mut record = 1_797_898_502_i64.to_le_bytes().to_vec();
    record.extend(120_000_i64.to_le_bytes());
    record.extend(kind.to_le_bytes());
    record.extend(code.to_le_bytes());
    record.extend(value.to_le_bytes());
    record
}

fn press(code: u16) -> Vec<u8> {
    record(1, code, 1)
}

fn hold(code: u16) -> Vec<u8> {
    record(1, code, 2)
}

fn let_go(code: u16) -> Vec<u8> {
    record(1, code, 0)
}

/// The end of a report.
fn report() -> Vec<u8> {
    record(0, 0, 0)
}

struct Bytes(DuplexStream);

impl AsyncRead for Bytes {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        space: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_read(context, space)
    }
}

impl Node for Bytes {
    fn allow(&self, _: &[u16]) -> io::Result<()> {
        Ok(())
    }
}

/// Reads some records, which arrive in parts of `size` bytes.
async fn presses(records: &[Vec<u8>], size: usize) -> Vec<KeyPress> {
    let (node, mut keys) = duplex(size);
    let bytes = records.concat();
    tokio::spawn(async move { keys.write_all(&bytes).await });
    let mut records = Records::of(Box::new(Bytes(node)));
    let mut pressed = vec![];
    while let Ok(key) = poll_fn(|context| records.poll_press(context)).await {
        pressed.push(key);
    }
    pressed
}

fn key(code: u16) -> KeyPress {
    KeyPress {
        code,
        ..KeyPress::default()
    }
}

fn repeat(code: u16) -> KeyPress {
    KeyPress {
        repeat: true,
        ..key(code)
    }
}

fn with_shift(code: u16) -> KeyPress {
    KeyPress {
        shift: true,
        ..key(code)
    }
}

#[tokio::test]
async fn which_presses_the_keyboard_sends() {
    let scan = record(4, 4, SPACE_BAR.into());
    let cases = [
        (
            "a press and its release",
            vec![scan, press(F), report(), let_go(F), report()],
            vec![key(F)],
        ),
        (
            "two presses",
            vec![press(SPACE_BAR), let_go(SPACE_BAR), press(SPACE_BAR)],
            vec![key(SPACE_BAR), key(SPACE_BAR)],
        ),
        (
            "another type with the same code",
            vec![record(3, F, 1)],
            vec![],
        ),
        (
            "an arrow that somebody holds",
            vec![press(RIGHT), hold(RIGHT), hold(RIGHT)],
            vec![key(RIGHT), repeat(RIGHT), repeat(RIGHT)],
        ),
        (
            "backspace that somebody holds",
            vec![press(BACKSPACE), hold(BACKSPACE)],
            vec![key(BACKSPACE), repeat(BACKSPACE)],
        ),
        (
            "another key that somebody holds",
            vec![press(F), hold(F)],
            vec![key(F)],
        ),
        (
            "the space bar that somebody holds",
            vec![press(SPACE_BAR), hold(SPACE_BAR)],
            vec![key(SPACE_BAR)],
        ),
        (
            "shift alone",
            vec![press(LEFT_SHIFT), let_go(LEFT_SHIFT)],
            vec![],
        ),
        (
            "a key with the left shift",
            vec![
                press(LEFT_SHIFT),
                press(RIGHT),
                let_go(LEFT_SHIFT),
                press(RIGHT),
            ],
            vec![with_shift(RIGHT), key(RIGHT)],
        ),
        (
            "a key with one shift of two",
            vec![
                press(LEFT_SHIFT),
                press(RIGHT_SHIFT),
                let_go(LEFT_SHIFT),
                press(RIGHT),
            ],
            vec![with_shift(RIGHT)],
        ),
        (
            "a shift whose release is lost",
            vec![press(LEFT_SHIFT), record(0, 3, 0), press(RIGHT)],
            vec![key(RIGHT)],
        ),
    ];
    for (name, records, want) in cases {
        for size in [1, 25, 4096] {
            assert_eq!(
                presses(&records, size).await,
                want,
                "{name}, {size} bytes at once"
            );
        }
    }
}

/// A mask replaces the one before it, so one without the space bar would take it away.
#[test]
fn every_mask_has_the_space_bar_and_the_shift_keys() {
    let letters = LETTERS.map(|(_, code)| code);
    for codes in [&[][..], &[47, 34], &letters] {
        let sent: Vec<u16> = (0..96 * 8)
            .filter(|code| has(&mask(codes), *code))
            .collect();
        let mut want = [codes, &[SPACE_BAR, LEFT_SHIFT, RIGHT_SHIFT]].concat();
        want.sort_unstable();
        assert_eq!(sent, want);
    }
}

fn queue() -> KeyQueue {
    KeyQueue::new(Clock::at(Time::from_nanoseconds(1)), "main")
}

fn all(queue: &KeyQueue) -> Vec<(u16, String)> {
    let keys = std::iter::from_fn(|| queue.next());
    keys.map(|key| (key.code, key.page)).collect()
}

fn on(code: u16, page: &str) -> (u16, String) {
    (code, page.to_owned())
}

#[tokio::test]
async fn the_keys_stay_in_order_with_the_page_that_was_open() {
    let queue = queue();
    queue.want("main", vec![ENTER], None);
    queue.add(key(ENTER));
    queue.add(key(SPACE_BAR));
    queue.want("songs", vec![DOWN], None);
    queue.add(key(DOWN));
    queue.add(key(ENTER));
    assert_eq!(
        all(&queue),
        [on(ENTER, "main"), on(SPACE_BAR, "main"), on(DOWN, "songs")]
    );
}

#[tokio::test(start_paused = true)]
async fn a_late_hit_of_a_pad_counts_for_the_page_where_it_was() {
    let clock = Clock::at(Time::from_nanoseconds(1));
    let queue = KeyQueue::new(clock.clone(), "main");
    let hit = |ago| KeyPress {
        pad: true,
        at: clock.now() - Span::millis(ago),
        ..key(SPACE_BAR)
    };
    sleep(Duration::from_millis(200)).await;
    queue.want("songs", vec![], None);
    sleep(Duration::from_millis(200)).await;
    queue.want("song", vec![], None);
    sleep(Duration::from_millis(100)).await;
    for ago in [350, 150, 50] {
        queue.add(hit(ago));
    }
    queue.add(key(SPACE_BAR));
    let want = ["main", "songs", "song", "song"].map(|page| on(SPACE_BAR, page));
    assert_eq!(all(&queue), want);
}

fn field_by_n() -> Option<NextField> {
    Some(NextField {
        by: &[N],
        page: "song name l1".to_owned(),
        keys: vec![ENTER],
    })
}

/// A key before N can light another row, close the page, or begin something, so that N does
/// nothing. Then the keys after N do what they would do if somebody typed slowly, but never on
/// another page.
#[tokio::test]
async fn the_keys_after_n_are_for_the_page_that_comes_from_it() {
    for (then, page) in [
        ("song name l2", "song name l2"),
        ("song", "song"),
        ("songs", "song name l1"),
        ("main", "song name l1"),
    ] {
        let queue = queue();
        queue.want("song", vec![N, ENTER], field_by_n());
        queue.add(key(N));
        queue.add(key(ENTER));
        assert_eq!(queue.next().unwrap().page, "song");
        queue.want(then, vec![ENTER], None);
        assert_eq!(all(&queue), [on(ENTER, page)], "{then}");
    }
}

/// The loop takes the key before N, and then it has the page from before N.
#[tokio::test]
async fn the_field_stays_open_until_the_loop_takes_n() {
    let queue = queue();
    queue.want("song", vec![N, ENTER], field_by_n());
    queue.add(key(ENTER));
    queue.add(key(N));
    queue.next();
    queue.want("song", vec![N, ENTER], field_by_n());
    queue.add(key(ENTER));
    assert_eq!(all(&queue), [on(N, "song"), on(ENTER, "song name l1")]);
}

/// Nobody types with a pad, so the next key is for the page.
#[tokio::test(start_paused = true)]
async fn a_pad_opens_no_field_before_the_loop_does() {
    let clock = Clock::at(Time::from_nanoseconds(1));
    let queue = KeyQueue::new(clock.clone(), "song");
    queue.want("song", vec![N, ENTER], field_by_n());
    let pad = true;
    let at = clock.now();
    queue.add(KeyPress { pad, at, ..key(N) });
    queue.add(key(ENTER));
    assert_eq!(all(&queue), [on(N, "song"), on(ENTER, "song")]);
}

/// The page named the key when somebody hit the pad, and it doesn't any more.
#[tokio::test(start_paused = true)]
async fn a_late_hit_of_a_pad_counts_when_its_key_did_something_then() {
    let clock = Clock::at(Time::from_nanoseconds(1));
    let queue = KeyQueue::new(clock.clone(), "main");
    let hit = |code| KeyPress {
        pad: true,
        at: clock.now() - Span::millis(40),
        ..key(code)
    };
    queue.want("main", vec![ENTER], None);
    sleep(Duration::from_millis(200)).await;
    queue.want("main", vec![DOWN], None);
    sleep(Duration::from_millis(20)).await;
    queue.add(hit(ENTER));
    queue.add(hit(DOWN));
    queue.add(key(ENTER));
    queue.add(key(DOWN));
    assert_eq!(all(&queue), [on(ENTER, "main"), on(DOWN, "main")]);
}

#[tokio::test(start_paused = true)]
async fn the_space_bar_always_has_room() {
    for pad in [false, true] {
        let press = |code| KeyPress {
            pad,
            at: Time::from_nanoseconds(1),
            ..key(code)
        };
        let queue = queue();
        queue.want("main", vec![ENTER], None);
        for _ in 0..48 {
            queue.add(press(ENTER));
        }
        queue.add(press(SPACE_BAR));
        let keys = all(&queue);
        assert_eq!((keys.len(), keys[16].0), (17, SPACE_BAR));
    }
}

#[tokio::test(start_paused = true)]
async fn the_queue_tells_the_reader_only_about_other_keys() {
    let queue = queue();
    queue.want("main", vec![28, 12], None);
    queue.changed().await;
    queue.want("songs", vec![12, 28], None);
    let told = tokio::time::timeout(Duration::from_secs(1), queue.changed()).await;
    assert!(told.is_err());
}

/// A keyboard with one node, which a test can unplug.
#[derive(Clone, Default)]
struct FakeKeyboard(Arc<Mutex<Plugged>>);

#[derive(Default)]
struct Plugged {
    /// Is `None` while the keyboard is away.
    keys: Option<DuplexStream>,
    absent: bool,
    /// What the kernel sends.
    mask: Vec<u16>,
    refuses: bool,
}

struct FakeNode(Bytes, FakeKeyboard);

impl AsyncRead for FakeNode {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        space: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_read(context, space)
    }
}

impl Node for FakeNode {
    fn allow(&self, codes: &[u16]) -> io::Result<()> {
        let mut plugged = self.1.plugged();
        if plugged.refuses {
            return Err(io::Error::from_raw_os_error(22));
        }
        plugged.mask = codes.to_vec();
        Ok(())
    }
}

impl FakeKeyboard {
    fn plugged(&self) -> MutexGuard<'_, Plugged> {
        self.0.lock().unwrap()
    }

    fn open(&self) -> Vec<Box<dyn Node>> {
        let mut plugged = self.plugged();
        if plugged.absent {
            return vec![];
        }
        let (node, keys) = duplex(4096);
        (plugged.keys, plugged.mask) = (Some(keys), vec![]);
        vec![Box::new(FakeNode(Bytes(node), self.clone()))]
    }

    fn set_absent(&self, absent: bool) {
        let mut plugged = self.plugged();
        plugged.absent = absent;
        plugged.keys = None;
    }

    /// Presses a key and lets it go.
    async fn hit(&self, code: u16) {
        let bytes = [press(code), report(), let_go(code), report()].concat();
        let (is_sent, keys) = {
            let mut plugged = self.plugged();
            let is_wanted = code == SPACE_BAR || plugged.mask.contains(&code);
            (plugged.refuses || is_wanted, plugged.keys.take())
        };
        let mut keys = keys.expect("the keyboard is there");
        if is_sent {
            keys.write_all(&bytes).await.unwrap();
        }
        self.plugged().keys = Some(keys);
        settle().await;
    }
}

/// Lets everything run that can, because the clock moves only after that.
async fn settle() {
    sleep(Duration::from_millis(1)).await;
}

struct Rig {
    fake: FakeKeyboard,
    keys: Arc<KeyQueue>,
    found: Arc<AtomicBool>,
    logs: Arc<Mutex<Vec<String>>>,
    task: JoinHandle<()>,
}

async fn rig() -> Rig {
    let (fake, keys) = (FakeKeyboard::default(), Arc::new(queue()));
    let (found, logs) = (
        Arc::new(AtomicBool::new(false)),
        Arc::new(Mutex::new(vec![])),
    );
    let keyboard = Keyboard {
        open: {
            let fake = fake.clone();
            move || std::future::ready(fake.open())
        },
        keys: keys.clone(),
        found: {
            let found = found.clone();
            move |is_there| found.store(is_there, Ordering::Relaxed)
        },
        log: {
            let logs = logs.clone();
            Arc::new(move |line| logs.lock().unwrap().push(line))
        },
    };
    let task = tokio::spawn(keyboard.run());
    settle().await;
    Rig {
        fake,
        keys,
        found,
        logs,
        task,
    }
}

impl Drop for Rig {
    fn drop(&mut self) {
        self.task.abort();
    }
}

#[tokio::test(start_paused = true)]
async fn the_keyboard_fills_the_queue() {
    let rig = rig().await;
    rig.fake.hit(F).await;
    rig.keys.want("song", vec![F], None);
    settle().await;
    rig.fake.hit(F).await;
    rig.fake.hit(Q).await;
    rig.fake.hit(SPACE_BAR).await;
    assert_eq!(all(&rig.keys), [on(F, "song"), on(SPACE_BAR, "song")]);
}

#[tokio::test(start_paused = true)]
async fn a_keyboard_that_comes_back_works_again() {
    let rig = rig().await;
    rig.keys.want("main", vec![F], None);
    rig.fake.hit(SPACE_BAR).await;
    rig.fake.set_absent(true);
    sleep(REOPEN + Duration::from_millis(5)).await;
    let was_there = rig.found.load(Ordering::Relaxed);
    rig.fake.set_absent(false);
    sleep(REOPEN).await;
    rig.fake.hit(F).await;
    assert_eq!(
        (was_there, rig.found.load(Ordering::Relaxed)),
        (false, true)
    );
    assert_eq!(all(&rig.keys), [on(SPACE_BAR, "main"), on(F, "main")]);
}

/// A kernel that refuses the mask sends every key, and the queue still has only the ones
/// that somebody wants.
#[tokio::test(start_paused = true)]
async fn a_kernel_that_refuses_the_mask() {
    let rig = rig().await;
    rig.fake.plugged().refuses = true;
    rig.keys.want("main", vec![F], None);
    settle().await;
    rig.fake.hit(Q).await;
    rig.fake.hit(F).await;
    assert_eq!(all(&rig.keys), [on(F, "main")]);
    let want = ["asking the kernel for the keys of the page: invalid argument"];
    assert_eq!(*rig.logs.lock().unwrap(), want);
}
