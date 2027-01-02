//! The startup probe of WirePlumber's container: are its Bluetooth endpoints registered?
//!
//! The kubelet restarts a container whose probe fails again and again, so the probe fails only
//! where a new WirePlumber helps: bluetoothd has an adapter, and no adapter advertises a profile
//! that bluetoothd hosts. Every other state passes:
//!
//! - The claim has no media bus, so WirePlumber registers nothing on this machine.
//! - The bus or bluetoothd doesn't answer. The Bluetooth operator's pod is down or starts, and a
//!   new WirePlumber would have nothing to register with.
//! - There is no adapter, because somebody removed the radio.
//!
//! Each end prints the state that it found, because `kubectl describe` shows a failed probe as
//! one line.

use std::thread::sleep;
use std::time::{Duration, Instant};

use crate::bluez::Profiles;
use crate::bus::{Bus, Event};
use supervise::daemon::ready;
use supervise::{say, warn};

/// Less than the `timeoutSeconds` of the probe. The kubelet counts a probe that takes longer as
/// failed, and shows no reason.
const LIMIT: Duration = Duration::from_secs(3);

/// The pause between two connections while the bus accepts none.
const RETRY: Duration = Duration::from_secs(1);

/// Returns the exit status of the probe for the bus at this address.
pub fn check(address: Option<&str>) -> i32 {
    let Some(address) = address else {
        say!("the claim includes no Bluetooth media bus, so no endpoints register here");
        return 0;
    };
    let until = Instant::now() + LIMIT;
    let profiles = match connect(address, until) {
        Err(error) => {
            say!(
                "the Bluetooth media bus does not respond, and a restart of this container registers nothing while the bus is gone: {error}"
            );
            return 0;
        }
        Ok(bus) => read(bus, until),
    };
    match profiles {
        Err(error) => say!(
            "bluetoothd does not return its managed objects, and a restart of this container registers nothing until it does: {error}"
        ),
        Ok(Profiles { found, .. }) if found.adapters == 0 => {
            say!("bluetoothd published no adapter, so there is no radio to advertise on");
        }
        Ok(Profiles { found, .. }) if found.registered => say!(
            "the adapter advertises a media profile that bluetoothd hosts, so WirePlumber's endpoints are registered"
        ),
        Ok(Profiles { hosted, .. }) => {
            warn!(
                "the adapter advertises none of the {hosted} media profiles that bluetoothd hosts, so WirePlumber's endpoints are gone, and only a restart of this container registers them again"
            );
            return 1;
        }
    }
    0
}

fn connect(address: &str, until: Instant) -> zbus::Result<Bus> {
    loop {
        let connected = Bus::open(address, &[]).and_then(|mut bus| {
            while !next(&mut bus, until)?.contains(&Event::Ready) {}
            Ok(bus)
        });
        if connected.is_ok() || Instant::now() + RETRY >= until {
            return connected;
        }
        sleep(RETRY);
    }
}

fn read(mut bus: Bus, until: Instant) -> zbus::Result<Profiles> {
    bus.read_profiles()?;
    loop {
        for event in next(&mut bus, until)? {
            if let Event::Profiles(profiles) = event {
                return Ok(profiles);
            }
        }
    }
}

/// Waits for the next thing that the bus says.
fn next(bus: &mut Bus, until: Instant) -> zbus::Result<Vec<Event>> {
    ready(&[bus.socket()], Some(until));
    if Instant::now() >= until {
        return Err(zbus::Error::Failure(format!(
            "no answer within {} seconds",
            LIMIT.as_secs()
        )));
    }
    bus.receive()
}
