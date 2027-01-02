//! What BlueZ's objects and signals say about WirePlumber's Bluetooth endpoints.
//!
//! A media endpoint exists only as long as the D-Bus connection that registered it. When the
//! Bluetooth operator's pod restarts, its dbus-daemon ends and every connection to the bus closes.
//! libdbus ends a program whose connection closes, but PipeWire's bluez5 plugin turns that
//! off, and it doesn't listen for the end of the connection. So WirePlumber goes on and doesn't
//! register again, the radio advertises no audio, and every container still reports Ready. A new
//! WirePlumber connects to the new dbus-daemon and registers its endpoints.
//!
//! bluetoothd adds a media profile's UUID to `UUIDs` of `org.bluez.Adapter1` when a client
//! registers an endpoint for it, and removes it when that client's connection closes.
//! `SupportedUUIDs` of `org.bluez.Media1` lists the media profiles that bluetoothd hosts. When the
//! two lists share a UUID, an endpoint is registered. No profile is named here, so a pod
//! that registers other roles passes too.

use std::collections::HashMap;

use zbus::message::Body;
use zbus::{MatchRule, Message, ObjectPath, Variant, message::Type};

use crate::registration::Found;

pub const SERVICE: &str = "org.bluez";
const BUS: &str = "org.freedesktop.DBus";
pub const OBJECT_MANAGER: &str = "org.freedesktop.DBus.ObjectManager";
const PROPERTIES: &str = "org.freedesktop.DBus.Properties";
const ADAPTER: &str = "org.bluez.Adapter1";
const MEDIA: &str = "org.bluez.Media1";

type Properties<'m> = HashMap<&'m str, Variant<'m>>;
type Interfaces<'m> = HashMap<&'m str, Properties<'m>>;
type Objects<'m> = HashMap<ObjectPath<'m>, Interfaces<'m>>;

/// The rules for the signals that `said` reads.
pub fn rules() -> zbus::Result<Vec<String>> {
    let rule = || MatchRule::builder().msg_type(Type::Signal);
    let properties = |interface| {
        rule()
            .sender(SERVICE)
            .interface(PROPERTIES)
            .member("PropertiesChanged")
            .arg(0, interface)
            .build()
    };
    let rules = [
        rule()
            .sender(BUS)
            .interface(BUS)
            .member("NameOwnerChanged")
            .arg(0, SERVICE)
            .build()?,
        rule().sender(SERVICE).interface(OBJECT_MANAGER).build()?,
        properties(ADAPTER)?,
        properties(MEDIA)?,
    ];
    Ok(rules.iter().map(ToString::to_string).collect())
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum News {
    /// The profiles of an adapter changed, or an adapter arrived or left.
    Changed,
    /// Another bluetoothd has the name, or none does.
    Owner,
}

/// Returns what a signal says about the registration, or nothing for every other signal.
pub fn said(signal: &Message) -> Option<News> {
    let header = signal.header();
    let body = signal.body();
    let member = header.member()?.as_str();
    let matters = |interface: &str| interface == ADAPTER || interface == MEDIA;
    let changed = match (header.interface()?.as_str(), member) {
        (BUS, "NameOwnerChanged") => {
            let (name, _, _): (&str, &str, &str) = body.deserialize().ok()?;
            return (name == SERVICE).then_some(News::Owner);
        }
        (OBJECT_MANAGER, "InterfacesAdded") => {
            let (_, added): (ObjectPath<'_>, Interfaces<'_>) = body.deserialize().ok()?;
            added.keys().any(|interface| matters(interface))
        }
        (OBJECT_MANAGER, "InterfacesRemoved") => {
            let (_, removed): (ObjectPath<'_>, Vec<&str>) = body.deserialize().ok()?;
            removed.iter().any(|interface| matters(interface))
        }
        (PROPERTIES, "PropertiesChanged") => {
            let (interface, changed, invalid): (&str, Properties<'_>, Vec<&str>) =
                body.deserialize().ok()?;
            let profiles = match interface {
                ADAPTER => "UUIDs",
                MEDIA => "SupportedUUIDs",
                _ => return None,
            };
            changed.contains_key(profiles) || invalid.contains(&profiles)
        }
        _ => false,
    };
    changed.then_some(News::Changed)
}

/// The profiles of every adapter that bluetoothd has.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Profiles {
    pub found: Found,
    /// How many media profiles bluetoothd hosts.
    pub hosted: usize,
}

/// Reads the answer to GetManagedObjects. One result covers all adapters: a machine with two radios
/// runs one Bluetooth operator pod, for the radio of this claim, and a registration on either
/// adapter means that WirePlumber still has its connection.
pub fn profiles(objects: &Body) -> zbus::Result<Profiles> {
    let objects: Objects<'_> = objects.deserialize()?;
    let mut profiles = Profiles {
        found: Found {
            adapters: 0,
            registered: false,
        },
        hosted: 0,
    };
    for interfaces in objects.values() {
        let Some(adapter) = interfaces.get(ADAPTER) else {
            continue;
        };
        profiles.found.adapters += 1;
        // An adapter with no Media1 hosts no media profile, so it never counts as registered.
        let hosted = uuids(interfaces.get(MEDIA), "SupportedUUIDs");
        profiles.hosted += hosted.len();
        profiles.found.registered |= uuids(Some(adapter), "UUIDs")
            .iter()
            .any(|uuid| !uuid.is_empty() && hosted.contains(uuid));
    }
    Ok(profiles)
}

/// The UUIDs in a property, without the spaces around them and in one case, because neither has a
/// meaning. A property that is missing or has another type has none.
fn uuids(properties: Option<&Properties<'_>>, name: &str) -> Vec<String> {
    let Some(Variant::Array(list)) = properties.and_then(|properties| properties.get(name)) else {
        return Vec::new();
    };
    list.iter()
        .filter_map(|uuid| match uuid {
            Variant::Str(uuid) => Some(uuid.trim().to_ascii_lowercase()),
            _ => None,
        })
        .collect()
}
