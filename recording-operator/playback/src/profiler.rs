//! Hears the clock of a device that nothing here is linked to.
//!
//! PipeWire's profiler tells its listeners the clock of every cycle of every
//! driver. A stream that is linked to a `Source` would know that clock too,
//! but it would be one more node that the driver of a recording has to wake in
//! each cycle, and its coming and going would change the recording's graph.
//!
//! The daemon makes a record of its cycles only while somebody listens. It's
//! made on the realtime thread after the cycle, without a lock or an
//! allocation, and sent from another thread.

use std::ffi::{CString, c_void};
use std::ptr;
use std::sync::Arc;
use std::sync::atomic::{AtomicU32, Ordering};

use pipewire as pw;
use pw::context::ContextRc;
use pw::registry::RegistryRc;
use pw::spa::pod::deserialize::PodDeserializer;
use pw::spa::pod::{Object, Pod, Value};
use pw::spa::sys as spa_sys;
use pw::sys as pw_sys;
use pw::types::ObjectType;

use crate::client::Reading;

/// The clock of the device, at the start of one of its cycles.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Heard {
    /// The run of PipeWire.
    pub cookie: u32,
    pub reading: Reading,
}

type Hear = dyn Fn(Heard) + Send + Sync;

/// Who hears the clock of which device.
#[derive(Clone)]
pub struct Clocks {
    /// The name of the device's node.
    pub device: String,
    hear: Arc<Hear>,
    /// The id of the node, or [`NOBODY`], and the cookie of the daemon.
    node: Arc<AtomicU32>,
    cookie: Arc<AtomicU32>,
}

/// An id that no node has.
const NOBODY: u32 = u32::MAX;

impl Clocks {
    /// `hear` is called on the PipeWire thread, once for each cycle.
    pub fn new(device: String, hear: impl Fn(Heard) + Send + Sync + 'static) -> Self {
        Self {
            device,
            hear: Arc::new(hear),
            node: Arc::new(AtomicU32::new(NOBODY)),
            cookie: Arc::default(),
        }
    }

    /// Says which node the device has now.
    pub(crate) fn look(&self, node: Option<u32>, cookie: u32) {
        self.node.store(node.unwrap_or(NOBODY), Ordering::Relaxed);
        self.cookie.store(cookie, Ordering::Relaxed);
    }

    fn profile(&self, pod: &[u8]) {
        let node = self.node.load(Ordering::Relaxed);
        for cycle in cycles(pod) {
            if let Some(reading) = cycle.clock_of(node) {
                (self.hear)(Heard {
                    cookie: self.cookie.load(Ordering::Relaxed),
                    reading,
                });
            }
        }
    }
}

/// One cycle of a driver.
#[derive(Debug, Default, PartialEq)]
struct Cycle {
    clock: Reading,
    driver: u32,
    followers: Vec<u32>,
}

impl Cycle {
    /// The clock that a node has, when it's in this cycle.
    fn clock_of(&self, node: u32) -> Option<Reading> {
        if self.clock.rate == 0 {
            None
        } else if self.driver == node {
            Some(self.clock)
        } else if self.followers.contains(&node) {
            // The delay is the one of the driver's own buffers.
            Some(Reading {
                delay: 0,
                ..self.clock
            })
        } else {
            None
        }
    }
}

/// Reads what the profiler sends: a struct with an object for each cycle.
fn cycles(pod: &[u8]) -> Vec<Cycle> {
    let Ok((_, Value::Struct(objects))) = PodDeserializer::deserialize_any_from(pod) else {
        return Vec::new();
    };
    let objects = objects.into_iter().filter_map(|value| match value {
        Value::Object(object) if object.type_ == spa_sys::SPA_TYPE_OBJECT_Profiler => Some(object),
        _ => None,
    });
    objects.filter_map(|object| cycle(&object)).collect()
}

fn cycle(object: &Object) -> Option<Cycle> {
    let mut cycle = Cycle::default();
    for property in &object.properties {
        let Value::Struct(fields) = &property.value else {
            continue;
        };
        match property.key {
            spa_sys::SPA_PROFILER_clock => cycle.clock = clock(fields)?,
            spa_sys::SPA_PROFILER_driverBlock => cycle.driver = id(fields)?,
            spa_sys::SPA_PROFILER_followerBlock => cycle.followers.push(id(fields)?),
            _ => {}
        }
    }
    Some(cycle)
}

fn id(fields: &[Value]) -> Option<u32> {
    match fields.first()? {
        Value::Int(id) => Some(*id as u32),
        _ => None,
    }
}

fn clock(fields: &[Value]) -> Option<Reading> {
    // The flags come first, and the name is the third.
    match fields {
        [
            Value::Int(_),
            Value::Int(id),
            _,
            Value::Long(nanoseconds),
            Value::Fraction(rate),
            Value::Long(position),
            Value::Long(duration),
            Value::Long(delay),
            ..,
        ] => Some(Reading {
            clock_id: *id as u32,
            position: *position as u64,
            // The rate is a fraction of a second for each sample.
            rate: rate.denom.checked_div(rate.num)?,
            nanoseconds: *nanoseconds as u64,
            duration: *duration as u64,
            delay: *delay,
        }),
        _ => None,
    }
}

/// Teaches the client's library the messages of the profiler, which are in a
/// module that client.conf doesn't name. Without them, nothing can listen to
/// it.
pub(crate) fn load(context: &ContextRc) -> bool {
    // SAFETY: the context is alive, the name ends with a zero, and the other
    // two are optional.
    let module = unsafe {
        pw_sys::pw_context_load_module(
            context.as_raw_ptr(),
            c"libpipewire-module-profiler".as_ptr(),
            ptr::null(),
            ptr::null_mut(),
        )
    };
    !module.is_null()
}

/// The connection to the daemon's profiler. The crate `pipewire` has no type
/// for it.
pub(crate) struct Profiler {
    proxy: *mut pw_sys::pw_proxy,
    /// What the daemon's library keeps pointers to.
    hook: Box<spa_sys::spa_hook>,
    _events: Box<pw_sys::pw_profiler_events>,
    _clocks: Box<Clocks>,
    /// The proxy must go before the connection.
    _registry: RegistryRc,
}

impl Profiler {
    pub(crate) fn bind(registry: &RegistryRc, id: u32, clocks: Clocks) -> Option<Self> {
        let interface = ObjectType::Profiler;
        let name = CString::new(interface.to_str()).ok()?;
        // SAFETY: the registry is alive, and the name is valid for the call.
        // The profiler has the interface that the name says, because the id
        // is the one of an object of that type.
        let proxy: *mut pw_sys::pw_proxy = unsafe {
            pw::spa::spa_interface_call_method!(
                registry.as_raw_ptr(),
                pw_sys::pw_registry_methods,
                bind,
                id,
                name.as_ptr(),
                pw_sys::PW_VERSION_PROFILER,
                0
            )
        }
        .cast();
        if proxy.is_null() {
            return None;
        }
        let clocks = Box::new(clocks);
        let events = Box::new(pw_sys::pw_profiler_events {
            version: 0,
            profile: Some(profile),
        });
        // SAFETY: a hook of zeros is one that isn't in a list.
        let mut hook: Box<spa_sys::spa_hook> = Box::new(unsafe { std::mem::zeroed() });
        // SAFETY: the hook, the events, and the clocks are in boxes that live
        // until drop has removed the hook.
        unsafe {
            pw_sys::pw_proxy_add_object_listener(
                proxy,
                &raw mut *hook,
                (&raw const *events).cast(),
                (&raw const *clocks).cast_mut().cast(),
            );
        }
        Some(Self {
            proxy,
            hook,
            _events: events,
            _clocks: clocks,
            _registry: registry.clone(),
        })
    }
}

impl Drop for Profiler {
    fn drop(&mut self) {
        pw::spa::utils::hook::remove(*self.hook);
        // SAFETY: bind made the proxy, and nothing else destroys it.
        unsafe { pw_sys::pw_proxy_destroy(self.proxy) };
        self.proxy = ptr::null_mut();
    }
}

unsafe extern "C" fn profile(data: *mut c_void, pod: *const spa_sys::spa_pod) {
    if pod.is_null() {
        return;
    }
    // SAFETY: `data` is what bind passed, and the pod is whole for as long as
    // this function runs.
    let (clocks, pod) = unsafe { (&*data.cast::<Clocks>(), Pod::from_raw(pod)) };
    clocks.profile(pod.as_bytes());
}

#[cfg(test)]
mod tests {
    use super::*;
    use pw::spa::pod::Property;
    use pw::spa::pod::PropertyFlags;
    use pw::spa::pod::serialize::PodSerializer;
    use pw::spa::utils::Fraction;
    use std::sync::Mutex;

    fn property(key: u32, fields: Vec<Value>) -> Property {
        Property {
            key,
            flags: PropertyFlags::empty(),
            value: Value::Struct(fields),
        }
    }

    /// A cycle as the profiler sends it, with the fields after those that are
    /// read left out.
    fn sent(driver: i32, followers: &[i32], position: i64) -> Value {
        let clock = vec![
            Value::Int(0),
            Value::Int(driver),
            Value::String("card".into()),
            Value::Long(7_000_000_000),
            Value::Fraction(Fraction {
                num: 1,
                denom: 48_000,
            }),
            Value::Long(position),
            Value::Long(1_024),
            Value::Long(1_100),
            Value::Double(1.0),
        ];
        let mut properties = vec![
            property(spa_sys::SPA_PROFILER_info, vec![Value::Long(1)]),
            property(spa_sys::SPA_PROFILER_clock, clock),
            property(spa_sys::SPA_PROFILER_driverBlock, vec![Value::Int(driver)]),
        ];
        properties.extend(
            followers
                .iter()
                .map(|id| property(spa_sys::SPA_PROFILER_followerBlock, vec![Value::Int(*id)])),
        );
        Value::Object(Object {
            type_: spa_sys::SPA_TYPE_OBJECT_Profiler,
            id: 0,
            properties,
        })
    }

    fn pod(value: &Value) -> Vec<u8> {
        PodSerializer::serialize(std::io::Cursor::new(Vec::new()), value)
            .unwrap()
            .0
            .into_inner()
    }

    /// The positions and delays that are heard of a node.
    fn heard(node: Option<u32>, value: &Value) -> Vec<(u64, i64)> {
        let heard = Arc::new(Mutex::new(Vec::new()));
        let clocks = Clocks::new("mixer".into(), {
            let heard = Arc::clone(&heard);
            move |said: Heard| {
                assert_eq!((said.cookie, said.reading.rate), (99, 48_000));
                let reading = said.reading;
                heard
                    .lock()
                    .unwrap()
                    .push((reading.position, reading.delay));
            }
        });
        clocks.look(node, 99);
        clocks.profile(&pod(value));
        let heard = heard.lock().unwrap();
        heard.clone()
    }

    #[test]
    fn only_the_clock_of_the_device_is_heard() {
        let both = Value::Struct(vec![
            sent(40, &[52], 1_000),
            sent(60, &[], 5_000),
            sent(40, &[52], 2_024),
        ]);
        assert_eq!(heard(Some(40), &both), [(1_000, 1_100), (2_024, 1_100)]);
        assert_eq!(heard(Some(60), &both), [(5_000, 1_100)]);
        assert_eq!(heard(Some(61), &both), []);
        assert_eq!(heard(None, &both), []);
    }

    #[test]
    fn a_device_with_the_clock_of_another_one_has_no_delay_of_its_own() {
        let both = Value::Struct(vec![sent(40, &[51, 52], 1_000)]);
        assert_eq!(heard(Some(52), &both), [(1_000, 0)]);
    }

    #[test]
    fn what_is_not_a_profile_is_ignored() {
        assert_eq!(heard(Some(40), &Value::Int(3)), []);
        assert_eq!(heard(Some(40), &Value::Struct(vec![Value::Int(3)])), []);
        assert_eq!(cycles(&[1, 2, 3]), []);
    }
}
