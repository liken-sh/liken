//! The port of a program that the kubelet and Prometheus read, over plain HTTP: `/healthz`,
//! `/readyz`, and `/metrics`.
//!
//! ```no_run
//! # async fn example() -> std::io::Result<()> {
//! let listener = tokio::net::TcpListener::bind("0.0.0.0:9200").await?;
//! let scrape = || {
//!     let mut scrape = metricsport::Scrape::default();
//!     scrape.family("liken_example_ready", metricsport::Kind::Gauge, "1 while it is ready.");
//!     scrape.sample("liken_example_ready", &[], 1.0);
//!     scrape.build("example", "dev");
//!     scrape.process();
//!     scrape.text()
//! };
//! metricsport::serve(listener, scrape, || true).await;
//! # Ok(())
//! # }
//! ```

mod port;
mod process;
mod scrape;

pub use port::serve;
pub use scrape::{Kind, Scrape};
