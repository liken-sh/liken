//! The screen that the harness runs: it hears the stream, and draws the
//! page when the page changes.

use std::sync::mpsc::{Receiver, channel};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Instant;

use iced_wgpu::Renderer;
use iced_widget::canvas::Canvas;
use iced_winit::core::{Color, Element, Length, Size, Theme};

use crate::dark;
use crate::harness::{Screen, Waker};
use crate::look;
use crate::page::{Layers, Layout, Page, Picture};
use crate::song::{self, Fetch};
use crate::stream::{self, Event, Heard};
use crate::studio::Studio;

pub struct Client {
    /// Where `control` serves the stream.
    url: String,
    heard: Option<Receiver<Event>>,
    /// Reads the waves of the song that is open.
    fetch: Option<Fetch>,
    studio: Studio,
    layout: Layout,
    page: Page,
    layers: Layers,
}

impl Client {
    pub fn new(url: String) -> Self {
        let studio = Studio::default();
        // Until the window says its size.
        let layout = Layout::new(Size::new(1920., 1080.));
        Self {
            url,
            heard: None,
            fetch: None,
            page: Page::of(&studio, layout, 0.0, None),
            studio,
            layout,
            layers: Layers::default(),
        }
    }

    /// Takes one event of the stream at second `at`. The page follows on the
    /// next [`Screen::tick`].
    pub fn hear(&mut self, heard: &Heard, at: f64) {
        self.studio.hear(heard, at);
    }

    /// Replay an overview at the same point in the stream as a network reply.
    pub fn overview(&mut self, text: &str) {
        if let Ok(doc) = serde_json::from_str(text) {
            self.hear(&Heard::Overview(Box::new(doc)), 0.);
        }
    }

    fn turn(&mut self, at: f64) -> bool {
        let page = Page::of(&self.studio, self.layout, at, Some(&self.page));
        let changed = self.layers.update(&self.page, &page);
        self.page = page;
        changed
    }
}

impl Screen for Client {
    fn background(&self) -> Color {
        if self.page.dark {
            return dark::BLACK;
        }
        look::background(self.page.status())
    }

    fn wake_by(&mut self, wake: Waker) {
        let (sender, receiver) = channel();
        // The loop has one way to wake it, and the stream and the waves need it.
        let wake = Arc::new(Mutex::new(wake));
        let wake = move || wake.lock().unwrap_or_else(PoisonError::into_inner)();
        let (waves, awake) = (sender.clone(), wake.clone());
        let pass = move |piece| {
            let event = Event {
                at: Instant::now(),
                heard: Heard::Wave(piece),
            };
            let received = waves.send(event).is_ok();
            awake();
            received
        };
        let address = self.url.trim_end_matches("/screen").to_owned() + "/waves";
        self.fetch = Some(Fetch::new(address, Box::new(pass)));
        stream::follow(self.url.clone(), sender, Box::new(wake));
        self.heard = Some(receiver);
    }

    fn pump(&mut self, at: f64) -> bool {
        let events: Vec<Event> = self.heard.iter().flat_map(Receiver::try_iter).collect();
        let now = Instant::now();
        for event in &events {
            let age = now.saturating_duration_since(event.at);
            self.studio.hear(&event.heard, at - age.as_secs_f64());
        }
        if events.is_empty() {
            return false;
        }
        if let Some(fetch) = &self.fetch {
            let page = song::open(self.studio.line());
            fetch.want(page.map(song::wanted).unwrap_or_default());
        }
        self.turn(at)
    }

    fn resize(&mut self, size: Size) {
        self.layout = Layout::new(size);
    }

    fn tick(&mut self, at: f64) {
        self.turn(at);
    }

    fn view(&self) -> Element<'_, (), Theme, Renderer> {
        Canvas::new(Picture {
            page: &self.page,
            layers: &self.layers,
            studio: &self.studio,
        })
        .width(Length::Fill)
        .height(Length::Fill)
        .into()
    }

    fn next_frame(&self, at: f64) -> Option<f64> {
        self.studio.next_change(at)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::studio::{Doubt, Status};

    fn line(text: &str) -> Heard {
        Heard::Line(text.into())
    }

    fn event(age: u64, text: &str) -> Event {
        Event {
            at: Instant::now() - std::time::Duration::from_secs(age),
            heard: line(text),
        }
    }

    /// The loop can hang for a while, and the lines wait for it.
    #[test]
    fn a_line_that_waited_is_as_old_as_its_arrival() {
        let mut client = Client::new(String::new());
        let (sender, receiver) = channel();
        client.heard = Some(receiver);

        sender.send(event(6, r#"{"state":"ready"}"#)).unwrap();
        client.pump(20.0);
        assert_eq!(client.studio.status(20.0), Status::Unknown(Doubt::Silent));

        sender.send(event(1, r#"{"state":"ready"}"#)).unwrap();
        client.pump(20.0);
        assert_eq!(client.studio.status(20.0), Status::Ready);
    }

    #[test]
    fn a_repeated_line_changes_nothing() {
        let mut client = Client::new(String::new());
        let (sender, receiver) = channel();
        client.heard = Some(receiver);

        sender.send(event(0, r#"{"state":"ready"}"#)).unwrap();
        assert!(client.pump(0.0), "the first line changed nothing");
        sender.send(event(0, r#"{"state":"ready"}"#)).unwrap();
        assert!(!client.pump(1.0), "a repeated line drew the page again");
        assert!(!client.pump(1.5), "an empty stream drew the page again");
    }

    #[test]
    fn the_background_follows_the_state() {
        let mut client = Client::new(String::new());
        let unknown = client.background();
        client.hear(&line(r#"{"state":"ready"}"#), 0.0);
        client.tick(0.0);
        assert_ne!(client.background(), unknown);
    }
}
