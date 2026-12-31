//! Which tracks belong together.

use std::collections::HashMap;

use recording::{Group, Snapshot, SourceEntry, Studio, StudioSpec, Track};

use super::{InputRow, InputTrack};
use crate::studio::{Wiring, current_instruments};

/// A set of tracks that belong together.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Unit {
    pub name: String,
    pub tracks: Vec<String>,
    pub instrument: bool,
    pub backing: bool,
}

/// The groups of a Studio whose names are right. The largest one comes first, so the
/// microphones of a kit are one row also when its overheads are a group in it.
pub fn units_of_groups(spec: &StudioSpec) -> Vec<Unit> {
    let Ok(wiring) = Wiring::resolve(spec) else {
        return Vec::new();
    };
    let unit = |group: &Group| {
        let channels = wiring
            .select(std::slice::from_ref(&group.name), &[])
            .unwrap_or_default();
        Unit {
            name: group.name.clone(),
            tracks: channels.into_iter().map(|channel| channel.name).collect(),
            ..Unit::default()
        }
    };
    let mut units: Vec<_> = spec.groups.iter().map(unit).collect();
    units.sort_by_key(|unit| std::cmp::Reverse(unit.tracks.len()));
    units
}

/// What a Studio says about its channels. An instrument comes before a backing track, and a
/// backing track before a group.
pub fn units_of(studio: &Studio) -> Vec<Unit> {
    let instruments = current_instruments(studio)
        .unwrap_or_default()
        .iter()
        .map(|each| Unit {
            name: each.name.clone(),
            tracks: each
                .returns
                .iter()
                .map(|back| back.channel.clone())
                .collect(),
            instrument: true,
            ..Unit::default()
        });
    let backing = studio.spec.backing_tracks.iter().map(|each| Unit {
        name: each.name.clone(),
        tracks: each.channels.clone(),
        backing: true,
        ..Unit::default()
    });
    let mut units: Vec<_> = instruments.chain(backing).collect();
    units.extend(units_of_groups(&studio.spec));
    units
}

/// What the snapshot of a session that is over says about its tracks.
pub fn units_of_session(taken: &Snapshot) -> Vec<Unit> {
    let instrument = |each: &recording::RecordedInstrument| Unit {
        name: each.name.clone(),
        tracks: each.returns.clone(),
        ..Unit::default()
    };
    let mut units: Vec<_> = taken.instruments.iter().map(instrument).collect();
    let entry = SourceEntry {
        name: taken.source.clone(),
        channels: taken.channels.clone(),
        ..SourceEntry::default()
    };
    let spec = StudioSpec {
        sources: vec![entry],
        groups: taken.groups.clone(),
        ..StudioSpec::default()
    };
    units.extend(units_of_groups(&spec));
    units
}

/// Gives each track to the first unit that has it. A unit whose tracks already belong to
/// another one, or that has every track, makes no row.
pub fn rows_of(tracks: &[Track], units: &[Unit]) -> Vec<InputRow> {
    let place: HashMap<&str, usize> = tracks
        .iter()
        .enumerate()
        .map(|(at, track)| (&*track.name, at))
        .collect();
    let mut taken = vec![false; tracks.len()];
    let mut rows: Vec<(usize, InputRow)> = Vec::new();
    let mut take = |taken: &mut Vec<bool>, name: &str, backing: bool, places: &[usize]| {
        let mut row = InputRow {
            name: name.to_owned(),
            backing,
            ..InputRow::default()
        };
        for at in places {
            taken[*at] = true;
            row.tracks.push(InputTrack {
                name: tracks[*at].name.clone(),
                number: tracks[*at].number,
                ..InputTrack::default()
            });
        }
        rows.push((places.iter().copied().min().unwrap_or_default(), row));
    };
    for unit in units {
        let places: Vec<usize> = unit
            .tracks
            .iter()
            .filter_map(|name| place.get(&**name).copied())
            .filter(|at| !taken[*at])
            .collect();
        let is_all = places.len() == tracks.len() && places.len() > 1;
        if places.is_empty() || places.len() < unit.tracks.len() || is_all {
            continue;
        }
        take(&mut taken, &unit.name, unit.backing, &places);
    }
    for (at, track) in tracks.iter().enumerate() {
        if taken[at] {
            continue;
        }
        if let Some(base) = track.name.strip_suffix("-left")
            && let Some(right) = place.get(&*format!("{base}-right")).copied()
            && !taken[right]
        {
            take(&mut taken, base, false, &[at, right]);
            continue;
        }
        take(&mut taken, &track.name, false, &[at]);
    }
    rows.sort_by_key(|(at, _)| *at);
    rows.into_iter().map(|(_, row)| row).collect()
}
