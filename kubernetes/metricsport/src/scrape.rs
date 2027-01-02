//! The text that Prometheus reads, in its format 0.0.4.

use std::fmt::Write;

/// The kind of a family of series.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    /// A number that only grows while the process runs.
    Counter,
    /// A number that goes up and down.
    Gauge,
}

/// The answer to one scrape.
#[derive(Debug, Default)]
pub struct Scrape(String);

impl Scrape {
    /// Begins a family, whose samples follow.
    pub fn family(&mut self, name: &str, kind: Kind, help: &str) {
        let kind = match kind {
            Kind::Counter => "counter",
            Kind::Gauge => "gauge",
        };
        let help = help.replace('\\', "\\\\").replace('\n', "\\n");
        let _ = writeln!(self.0, "# HELP {name} {help}\n# TYPE {name} {kind}");
    }

    /// Adds one series of the family.
    pub fn sample(&mut self, name: &str, labels: &[(&str, &str)], value: f64) {
        self.0.push_str(name);
        for (index, (label, text)) in labels.iter().enumerate() {
            let text = text
                .replace('\\', "\\\\")
                .replace('"', "\\\"")
                .replace('\n', "\\n");
            let opens = if index == 0 { '{' } else { ',' };
            let _ = write!(self.0, "{opens}{label}=\"{text}\"");
        }
        if !labels.is_empty() {
            self.0.push('}');
        }
        let _ = writeln!(self.0, " {value}");
    }

    /// Adds a family of one series with no label.
    pub fn single(&mut self, name: &str, kind: Kind, help: &str, value: f64) {
        self.family(name, kind, help);
        self.sample(name, &[], value);
    }

    /// Adds the release that runs.
    pub fn build(&mut self, component: &str, version: &str) {
        let name = "liken_build_info";
        let help = "Always 1. The component and version label the release running.";
        self.family(name, Kind::Gauge, help);
        self.sample(name, &[("component", component), ("version", version)], 1.0);
    }

    /// The whole text.
    pub fn text(self) -> String {
        self.0
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_family_has_its_help_its_kind_and_its_series() {
        let mut scrape = Scrape::default();
        scrape.family("films_total", Kind::Counter, "Films,\nby \\ kind.");
        scrape.sample(
            "films_total",
            &[("kind", "a \"short\""), ("year", "1902")],
            3.0,
        );
        scrape.single("screens", Kind::Gauge, "Screens.", 0.5);
        scrape.build("cinema", "dev");
        assert_eq!(
            scrape.text(),
            r#"# HELP films_total Films,\nby \\ kind.
# TYPE films_total counter
films_total{kind="a \"short\"",year="1902"} 3
# HELP screens Screens.
# TYPE screens gauge
screens 0.5
# HELP liken_build_info Always 1. The component and version label the release running.
# TYPE liken_build_info gauge
liken_build_info{component="cinema",version="dev"} 1
"#
        );
    }
}
