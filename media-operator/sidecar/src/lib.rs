//! The containers that media-operator runs beside another program. Each has a mode of
//! its own: `command` is the command sidecar of a playback pod, and `remote` is the pod that
//! reads a controller.

pub mod command;
pub mod logline;
pub mod remote;
pub mod topics;
