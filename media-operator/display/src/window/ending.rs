//! How the program ends while a file is still being read.
//!
//! The display reads art, spans, subtitles, and thumbnails from the media
//! mount on tokio's blocking threads. A read from a mount that has stopped
//! answering never returns, and dropping a tokio runtime waits for its
//! blocking threads without a limit. So the frame loop runs on a runtime
//! that leaves those threads behind when it is dropped, and they end with
//! the process.

use iced::Executor;

type Runtime = iced::executor::Default;

/// The runtime of the frame loop. It is `None` only while it is dropped.
pub struct Unwaited(Option<Runtime>);

impl Unwaited {
    fn runtime(&self) -> &Runtime {
        self.0.as_ref().expect("a runtime until the drop")
    }
}

impl Executor for Unwaited {
    fn new() -> std::io::Result<Self> {
        <Runtime as Executor>::new().map(|runtime| Self(Some(runtime)))
    }

    fn spawn(&self, future: impl Future<Output = ()> + Send + 'static) {
        Executor::spawn(self.runtime(), future);
    }

    fn block_on<T>(&self, future: impl Future<Output = T>) -> T {
        Executor::block_on(self.runtime(), future)
    }

    fn enter<R>(&self, f: impl FnOnce() -> R) -> R {
        Executor::enter(self.runtime(), f)
    }
}

impl Drop for Unwaited {
    fn drop(&mut self) {
        if let Some(runtime) = self.0.take() {
            runtime.shutdown_background();
        }
    }
}

#[cfg(test)]
mod tests {
    use std::sync::mpsc;
    use std::time::Duration;

    use super::*;

    /// A read that never returns does not hold up the end of the program.
    #[test]
    fn a_hung_read_does_not_delay_the_end() {
        let (release, hung) = mpsc::channel::<()>();
        let (started, reading) = mpsc::channel();
        let (ended, end) = mpsc::channel();
        std::thread::spawn(move || {
            let runtime = Unwaited::new().expect("a runtime");
            runtime.enter(|| {
                tokio::task::spawn_blocking(move || {
                    let _ = started.send(());
                    let _ = hung.recv();
                })
            });
            reading.recv().expect("the read starts");
            drop(runtime);
            let _ = ended.send(());
        });
        let ended = end.recv_timeout(Duration::from_secs(5));
        drop(release);
        assert!(ended.is_ok(), "the end waited for the read");
    }
}
