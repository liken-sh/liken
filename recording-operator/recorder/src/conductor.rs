//! `recorder conduct`, which sends a MIDI clock at the speed of an audio
//! interface. CONDUCTOR.md has its contract.

pub mod bars;
pub mod board;
pub mod cable;
pub mod chords;
pub mod command;
pub mod contract;
pub mod desk;
pub mod inbox;
pub mod message;
pub mod prompter;
pub mod server;
pub mod sink;

/// Runs `run` while another thread has the lock, as a thread has it that lost
/// its CPU. Fails when `run` waits for that thread.
#[cfg(test)]
#[track_caller]
fn while_locked<T: Send>(lock: &std::sync::Mutex<T>, run: impl FnOnce()) {
    use std::sync::mpsc::channel;

    let (locked, is_locked) = channel();
    let (done, is_done) = channel();
    let has_waited = std::thread::scope(|scope| {
        let holder = scope.spawn(move || {
            let _guard = lock.lock().unwrap();
            locked.send(()).unwrap();
            is_done
                .recv_timeout(std::time::Duration::from_secs(10))
                .is_err()
        });
        is_locked.recv().unwrap();
        run();
        let _ = done.send(());
        holder.join().unwrap()
    });
    assert!(!has_waited, "it waited for the thread that has the lock");
}
