//! Whether a file is the one that its record was made from.

use std::fs;

use tempfile::tempdir;
use volume::identity::{ACTIVE_AREA_MEASUREMENT, IMAGE_MEASUREMENT};
use volume::ledger::{Image, Probe, Stream, StreamColor};
use volume::{Kind, Time, Volume, earlier_file_at, identity_of, made_before};

fn stream(kind: &str, codec: &str) -> Stream {
    Stream {
        kind: kind.into(),
        codec: codec.into(),
        ..Stream::default()
    }
}

fn probe(size: i64, modified: i64) -> Probe {
    Probe {
        path: "film.mkv".into(),
        size,
        modified,
        ..Probe::default()
    }
}

#[test]
fn what_an_earlier_file_left() {
    let replaced = Probe {
        replaced: Time::from_unix(70),
        ..probe(10, 5)
    };
    // The record, the size and the time of the file, and the seconds before which
    // the outputs and the probe are of an earlier file.
    for (record, size, modified, earlier, probe_earlier) in [
        (probe(10, 5), 10, 5, 0, 0),
        (probe(10, 5), 11, 5, 100, 100),
        (probe(10, 5), 10, 6, 0, 100),
        (probe(0, 0), 10, 0, 0, 0),
        (replaced.clone(), 10, 5, 70, 70),
        (replaced.clone(), 10, 6, 70, 100),
        (replaced, 11, 6, 100, 100),
    ] {
        let identity = identity_of(&record, size, modified, || 100);
        assert_eq!(
            (identity.cutoff("color"), identity.cutoff("probe")),
            (earlier, probe_earlier)
        );
        assert_eq!(identity.size_changed, earlier == 100);
    }
}

#[test]
fn a_new_record_says_when_the_file_was_replaced() {
    let held = Probe {
        replaced: Time::from_unix(70),
        ..probe(10, 5)
    };
    let replaced = |size, held: Option<&Probe>| probe(size, 9).replacing(held, || 100).replaced;

    assert_eq!(replaced(10, None), Time::default());
    assert_eq!(replaced(10, Some(&held)), Time::from_unix(70));
    assert_eq!(replaced(11, Some(&held)), Time::from_unix(100));
}

#[test]
fn a_record_from_before_a_measurement_is_incomplete() {
    let with = |streams: &[Stream]| Probe {
        streams: streams.to_vec(),
        ..probe(10, 5)
    };
    let subtitles = with(&[stream("subtitle", "hdmv_pgs_subtitle")]);
    assert!(subtitles.uncounted() && subtitles.unmeasured() && !subtitles.lacks_active_area());
    let video = with(&[stream("video", "hevc")]);
    assert!(!video.uncounted() && !video.unmeasured() && video.lacks_active_area());
    let text = Probe {
        path: "film.en.SRT".into(),
        ..probe(10, 5)
    };
    assert!(text.uncounted());

    let mut measured = subtitles;
    (measured.counted, measured.measured) = (true, true);
    measured.streams[0].image = Some(Image::default());
    assert!(measured.earlier_images() && measured.unmeasured());
    measured.measurement = IMAGE_MEASUREMENT;
    assert!(!measured.unmeasured() && !measured.uncounted());
}

#[test]
fn a_new_probe_keeps_the_measurements_of_the_same_file() {
    let streams = vec![stream("video", "hevc"), stream("subtitle", "dvd_subtitle")];
    let new = Probe {
        streams: streams.clone(),
        ..probe(10, 5)
    };
    let mut held = new.clone();
    (held.measured, held.measurement) = (true, IMAGE_MEASUREMENT);
    held.active_area_measurement = ACTIVE_AREA_MEASUREMENT;
    held.streams[1].image = Some(Image::default());

    let mut kept = new.clone();
    assert_eq!(kept.keep_current_measurements(Some(&held)), (true, true));
    assert_eq!(kept, held);

    held.measurement -= 1;
    let mut areas = new.clone();
    assert_eq!(areas.keep_current_measurements(Some(&held)), (false, true));
    assert_eq!(areas.streams[1].image, None);

    held.modified += 1;
    let mut other = new.clone();
    assert_eq!(other.keep_current_measurements(Some(&held)), (false, false));
    assert_eq!(other.keep_current_measurements(None), (false, false));
    assert_eq!(other, new);
}

#[test]
fn the_tiles_are_of_the_largest_video() {
    let video = |width, height, transfer: &str| Stream {
        width,
        height,
        color: StreamColor {
            transfer: transfer.into(),
            ..StreamColor::default()
        },
        ..stream("video", "hevc")
    };
    let of = |streams: &[Stream]| {
        let probe = Probe {
            streams: streams.to_vec(),
            ..probe(10, 5)
        };
        probe.tile_stream().map(|(index, _)| index)
    };

    assert_eq!(of(&[stream("audio", "aac")]), None);
    assert_eq!(of(&[video(0, 0, "")]), None);
    assert_eq!(
        of(&[
            video(640, 480, ""),
            video(1920, 1080, ""),
            video(1920, 1080, "bt709")
        ]),
        Some(1)
    );
    assert!(video(1, 1, "smpte2084").is_hdr() && video(1, 1, "arib-std-b67").is_hdr());
    assert!(!video(1, 1, "").is_hdr() && !video(1, 1, "bt709").is_hdr());
    let dolby = |depth| Stream {
        dolby_vision: true,
        depth,
        ..video(1, 1, "")
    };
    assert!(dolby(10).is_hdr() && !dolby(8).is_hdr());
}

#[test]
fn the_outputs_of_an_earlier_file_on_the_disk() {
    let dir = tempdir().unwrap();
    let film = dir.path().join("film.mkv");
    fs::write(&film, "0123456789").unwrap();
    let earlier = || earlier_file_at(Kind::Movies, &film).unwrap();
    assert_eq!(earlier(), 0);

    let note = |size| {
        let record = probe(size, 5);
        Volume::new("")
            .update_ledger(dir.path(), "probe", |ledger| {
                ledger.note_probe(record.clone())
            })
            .unwrap();
    };
    note(10);
    assert_eq!(earlier(), 0);
    note(11);
    let replaced = volume::change_time(&film).unwrap();
    assert_eq!(earlier(), replaced);

    assert!(made_before(&film, i64::MAX));
    assert!(!made_before(&film, 0) && !made_before(&dir.path().join("gone"), i64::MAX));
}
