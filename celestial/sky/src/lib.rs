//! Answers to questions about positions and times in the sky.
//!
//! [`sky::Sky`] answers a question, and [`server`] serves it over HTTP.
//! The [README](https://github.com/liken-sh/liken/tree/main/celestial/sky)
//! documents each question and its answer.

pub mod bodies;
pub mod crossing;
pub mod horizon;
pub mod instant;
pub mod night;
pub mod observer;
pub mod orientation;
pub mod question;
pub mod rise;
pub mod server;
pub mod site;
pub mod sky;
pub mod socket;
pub mod track;
