//! The elements that the facts write, in the form that Kodi and Jellyfin read.
//! Each element starts at the margin, and the edit indents it.

use crate::facts::Site;
use crate::people::Actor;
use crate::streams::escaped;

/// One element with text in it. A line break stays one, so a plot of several
/// paragraphs reads as if a person wrote it.
pub fn text_element(name: &str, value: &str) -> String {
    let mut text = String::with_capacity(value.len());
    for character in value.chars() {
        match character {
            '&' => text += "&amp;",
            '<' => text += "&lt;",
            '>' => text += "&gt;",
            _ => text.push(character),
        }
    }
    format!("<{name}>{text}</{name}>")
}

/// What the overview writes. An empty value writes no element.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Overview {
    pub plot: String,
    pub genres: Vec<String>,
    pub studios: Vec<String>,
    /// The people who created a series.
    pub creators: Vec<String>,
    pub premiered: String,
    pub runtime_minutes: i64,
}

pub fn overview_elements(overview: &Overview) -> Vec<String> {
    let mut elements = Vec::new();
    if !overview.plot.is_empty() {
        elements.push(text_element("plot", &overview.plot));
    }
    for (name, values) in [
        ("genre", &overview.genres),
        ("studio", &overview.studios),
        ("creator", &overview.creators),
    ] {
        elements.extend(values.iter().map(|value| text_element(name, value)));
    }
    if !overview.premiered.is_empty() {
        elements.push(text_element("premiered", &overview.premiered));
    }
    if overview.runtime_minutes > 0 {
        elements.push(text_element(
            "runtime",
            &overview.runtime_minutes.to_string(),
        ));
    }
    elements
}

/// One site's score. Kodi reads one score as the default, and that is the one
/// of TMDb. With no votes, the element doesn't name a number of them.
pub fn rating_element(site: Site, value: f64, votes: i64) -> String {
    let (name, max) = (site.name(), site.max());
    let default = match site {
        Site::Tmdb => " default=\"true\"",
        _ => "",
    };
    let votes = match votes > 0 {
        true => format!("\n  <votes>{votes}</votes>"),
        false => String::new(),
    };
    format!(
        "<rating name=\"{name}\" max=\"{max}\"{default}>\n  <value>{value}</value>{votes}\n</rating>"
    )
}

/// The cast, then the directors, then the writers.
pub fn credits_elements(cast: &[Actor], directors: &[String], writers: &[String]) -> Vec<String> {
    let mut elements: Vec<_> = cast.iter().map(actor_element).collect();
    for (name, people) in [("director", directors), ("writer", writers)] {
        elements.extend(people.iter().map(|person| text_element(name, person)));
    }
    elements
}

fn actor_element(actor: &Actor) -> String {
    let mut lines = vec![text_element("name", &actor.name)];
    if !actor.role.is_empty() {
        lines.push(text_element("role", &actor.role));
    }
    lines.push(text_element("order", &actor.order.to_string()));
    if !actor.thumb.is_empty() {
        lines.push(text_element("thumb", &actor.thumb));
    }
    format!("<actor>\n  {}\n</actor>", lines.join("\n  "))
}

/// The id of the title at one provider. `default` marks the one that a player
/// takes first. Both go in as they are, and no id has a character with a meaning.
pub fn unique_id_element(provider: &str, id: &str, default: bool) -> String {
    let mark = if default { " default=\"true\"" } else { "" };
    format!("<uniqueid type=\"{provider}\"{mark}>{id}</uniqueid>")
}

/// The root elements of a film, a series, and an episode.
pub const ROOT_MOVIE: &str = "movie";
pub const ROOT_SERIES: &str = "tvshow";
pub const ROOT_EPISODE: &str = "episodedetails";

/// The smallest document that a player reads: the root element and a title.
/// The facts edit it from there.
pub fn minimal(root: &str, title: &str) -> Vec<u8> {
    let title = escaped(title);
    format!(
        "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<{root}>\n  <title>{title}</title>\n</{root}>\n"
    )
    .into_bytes()
}
