//! `studio-screen` shows whether a studio is being recorded. The library
//! has everything but the process setup, so the tests can draw a picture
//! without a window.

pub mod client;
pub use screen_contract as contract;
pub mod dark;
pub mod elapsed;
pub mod harness;
pub mod history;
pub mod look;
pub mod meter;
pub mod overview;
pub mod page;
pub mod score;
pub mod song;
pub mod stream;
pub mod studio;
pub mod words;
