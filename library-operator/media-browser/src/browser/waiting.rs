// The play request that waits for a session with the broker.
//
// The bus refuses an event while there is no session, and never sends it
// later. A person who chose a film still looks at its loading state then,
// so the browser keeps that one request and sends it when a session
// starts. The request waits only as long as its loading state is on the
// screen: a film that starts after the person went back, chose something
// else, or left the room is a film that nobody asked for.

use super::{Art, Browser, Source};

pub(super) struct Request {
    pub(super) payload: Vec<u8>,
    // What the person asked for and how many files answer it, in the words
    // of the log.
    pub(super) asked: String,
    pub(super) files: String,
}

impl<S: Source, A: Art> Browser<S, A> {
    // Send a request, or keep it where the bus refuses it.
    pub(super) fn send_request(&mut self, request: Request) {
        self.publish_request(request, "sent a request for");
    }

    // Send the request that waits, where there is one. It leaves the
    // browser with the send, so a later session sends nothing. Where the
    // session ended again before the send, it goes on waiting.
    pub(super) fn send_waiting(&mut self) {
        if let Some(request) = self.waiting.take() {
            self.publish_request(request, "sent the request that waited, for");
        }
    }

    // Drop the request that waits, where there is one.
    pub(super) fn forget_waiting(&mut self, why: &str) {
        if let Some(Request { asked, .. }) = self.waiting.take() {
            self.log.line(format!(
                "{asked}: forgot the request that waited, because {why}"
            ));
        }
    }

    // A request is an event, so the broker does not retain it: a broker
    // that held the last one would replay it to the operator on every
    // reconnect.
    fn publish_request(&mut self, request: Request, did: &str) {
        let Some(bus) = &self.bus else {
            return;
        };
        let Request { asked, files, .. } = &request;
        match bus.event(&self.play_topic, request.payload.clone()) {
            Ok(()) => self
                .log
                .line(format!("{asked}: {did} {files} on {}", self.play_topic)),
            Err(error) => {
                self.log.line(format!(
                    "{asked}: waits for the next session with the broker, because {error}"
                ));
                self.waiting = Some(request);
            }
        }
    }
}
