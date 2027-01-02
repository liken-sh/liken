//! The watch of the registration over the Bluetooth media bus.

use std::os::fd::BorrowedFd;
use std::time::{Duration, Instant};

use crate::bluez::{self, News};
use crate::bus::{Bus, Event};
use crate::registration::{Registration, Step};
use crate::wireplumber::Watch;
use supervise::{say, warn};

pub struct RegistrationWatch {
    address: String,
    began: Instant,
    registration: Registration,
    bus: Option<Bus>,
}

impl RegistrationWatch {
    pub fn new(address: &str, now: Instant) -> RegistrationWatch {
        RegistrationWatch {
            address: address.to_owned(),
            began: now,
            registration: Registration::new(),
            bus: None,
        }
    }

    /// Takes the signals before the answers, whatever their order was. So an answer that arrives
    /// together with the news of another bluetoothd doesn't count, and a signal beside the last
    /// miss gets one more read.
    fn follow(&mut self, now: Duration, events: &[Event]) -> Option<Step> {
        if events.contains(&Event::News(News::Owner)) {
            self.fail(now, "bluetoothd changed its owner");
            return None;
        }
        let mut step = None;
        if events.contains(&Event::News(News::Changed)) {
            step = self.registration.changed(now);
        }
        for event in events {
            match event {
                Event::Ready => step = Some(self.registration.subscribed(now)),
                Event::Profiles(profiles) => {
                    if self.registration.is_reconnecting() {
                        say!(
                            "reconnected to the Bluetooth media bus and read the adapter profiles"
                        );
                    }
                    step = self.registration.found(now, profiles.found);
                }
                Event::News(_) => {}
            }
        }
        step
    }

    fn fail(&mut self, now: Duration, reason: &str) {
        self.bus = None;
        if let Some(pause) = self.registration.failed(now) {
            warn!(
                "watching WirePlumber's registration: {reason}, reconnecting in {} s",
                pause.as_secs()
            );
        }
    }
}

impl Watch for RegistrationWatch {
    fn socket(&self) -> Option<BorrowedFd<'_>> {
        self.bus.as_ref().map(Bus::socket)
    }

    fn deadline(&self) -> Instant {
        self.began + self.registration.deadline()
    }

    fn is_lost(&mut self, now: Instant) -> bool {
        let now = now.duration_since(self.began);
        let mut step = match self.bus.as_mut().map(Bus::receive) {
            None => None,
            Some(Ok(events)) => self.follow(now, &events),
            Some(Err(error)) => {
                self.fail(now, &error.to_string());
                None
            }
        };
        if step.is_none() {
            step = self.registration.due(now);
        }
        match step {
            Some(Step::Lost) => return true,
            Some(Step::GiveUp) => self.fail(now, "the bus did not answer in time"),
            Some(Step::Connect) => {
                match bluez::rules().and_then(|rules| Bus::open(&self.address, &rules)) {
                    Ok(bus) => self.bus = Some(bus),
                    Err(error) => self.fail(now, &error.to_string()),
                }
            }
            Some(Step::Read) => {
                if let Some(Err(error)) = self.bus.as_mut().map(Bus::read_profiles) {
                    self.fail(now, &error.to_string());
                }
            }
            None => {}
        }
        false
    }
}
