//! How the containers of one library Job learn that a phase has ended.
//!
//! All containers of a Job start together, so a phase can't wait on the kubelet for the phase
//! before it. Each phase writes a mark on a volume of the pod when it ends, and the phases that
//! need it read the mark. The volume is an emptyDir, so a pod that is tried again starts with no
//! mark.
//!
//! A container that the kernel kills writes no mark. So each phase holds a lock on a running file
//! of its own for its whole life, and the kernel releases it when the process ends, however it
//! ends. A running file with a free lock and no mark beside it is a phase that died.

mod board;
mod watch;

pub use board::{Board, PhaseEnd};
pub use watch::Watch;

/// The directory of the phases volume, and the phases that a container waits for. The first is
/// empty for a program that runs alone.
pub const PHASES_VARIABLE: &str = "LIBRARY_PHASES";
pub const PHASE_NEEDS_VARIABLE: &str = "LIBRARY_PHASE_NEEDS";

/// The phase of the walk. A phase has the name of its container.
pub const SCAN_PHASE: &str = "scan";
