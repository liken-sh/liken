//! The end of a program that has a fault.

use std::panic;
use std::process;

/// The exit status, which is also the one of a panic in `main`.
const STATUS: i32 = 101;

/// Has a panic of any task end the process, and then the kubelet starts the container again. The
/// runtime would only end the task, and a control whose keyboard nobody reads any more, or whose
/// press never comes to an end, looks healthy.
pub fn end_the_process() {
    let says = panic::take_hook();
    panic::set_hook(Box::new(move |panic| {
        says(panic);
        process::exit(STATUS);
    }));
}
