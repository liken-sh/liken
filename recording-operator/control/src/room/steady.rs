//! What of a line is news. A change of the levels or the notes can wait a moment, and every
//! other one goes out at once.

use screen_contract::{Channel, Instrument, Line};

/// Returns a line without what moves all the time.
pub fn steady(line: &Line) -> Line {
    let mut line = line.clone();
    line.now = Some(0.0);
    for each in &mut line.instruments {
        // Whether the notes are saved is as important as the state.
        *each = Instrument {
            name: std::mem::take(&mut each.name),
            saving: each.saving,
            ..Instrument::default()
        };
    }
    for each in &mut line.sequencers {
        each.plays = Channel::default();
    }
    for each in &mut line.tracks {
        (each.peak, each.rms, each.pitch, each.chord) = (None, None, None, None);
    }
    if let Some(session) = &mut line.session {
        (session.seconds, session.free_seconds) = (0.0, None);
    }
    if let Some(song) = &mut line.play_along {
        (song.delay, song.left, song.heard) = (None, None, None);
    }
    if let Some(page) = &mut line.page {
        if let Some(goes) = &mut page.r#loop {
            (goes.from, goes.until) = (None, None);
        }
        if let Some(chart) = &mut page.chart {
            chart.position = 0.0;
        }
    }
    line
}

#[cfg(test)]
mod tests {
    use serde_json::{from_value, json};

    use super::*;

    #[test]
    fn the_times_of_a_chord_wait_for_the_next_line() {
        let line = |r#loop| -> Line {
            let page = json!({"name": "song", "loop": r#loop});
            from_value(json!({"now": 0, "page": page})).expect("it is a line")
        };
        let timed = line(json!({"bars": [["Am"]], "from": 1, "until": 2}));
        let steady_one = line(json!({"bars": [["Am"]]}));
        assert_ne!(timed, steady_one);
        assert_eq!(steady(&timed), steady_one);
    }
}
