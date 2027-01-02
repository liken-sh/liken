use std::io;

use serde::Deserialize;

use super::*;
use crate::recorded;

impl ReadAt for Vec<u8> {
    fn read_at(&self, data: &mut [u8], offset: u64) -> io::Result<usize> {
        let rest = self.get(offset as usize..).unwrap_or_default();
        let read = rest.len().min(data.len());
        data[..read].copy_from_slice(&rest[..read]);
        Ok(read)
    }
}

#[derive(Debug, Deserialize, PartialEq)]
struct Read {
    language: String,
    name: String,
    forced: bool,
    hearing_impaired: bool,
    commentary: bool,
    cues: usize,
    miss: String,
    text: String,
}

#[derive(Deserialize)]
struct Case {
    data: String,
    size: i64,
    miss: String,
    tracks: Vec<Read>,
}

#[test]
fn a_video_has_the_tracks_that_were_recorded() {
    recorded::each("subtitles/tracks.jsonl", |case: Case| {
        let data = recorded::bytes(&case.data);
        let (got, miss) = match Video::open(&data, case.size) {
            Ok(video) => (
                video
                    .tracks
                    .iter()
                    .map(|track| read(&video, track, 1))
                    .collect(),
                String::new(),
            ),
            Err(error) => (Vec::new(), error.to_string()),
        };
        assert_eq!(miss, case.miss, "{}", case.data);
        assert_eq!(got, case.tracks, "{}", case.data);
    });
}

fn read(video: &Video, track: &Track, width: usize) -> Read {
    let (text, miss) = match video.cues(track, width) {
        Ok(cues) => (sub_rip(&cues), String::new()),
        Err(error) => (String::new(), error.to_string()),
    };
    Read {
        language: track.language.clone(),
        name: track.name.clone(),
        forced: track.forced,
        hearing_impaired: track.hearing_impaired,
        commentary: track.commentary,
        cues: track.cues,
        miss,
        text,
    }
}

#[test]
fn several_reads_at_once_give_the_same_text() {
    recorded::each("subtitles/tracks.jsonl", |case: Case| {
        let data = recorded::bytes(&case.data);
        let Ok(video) = Video::open(&data, case.size) else {
            return;
        };
        for (track, want) in video.tracks.iter().zip(&case.tracks) {
            let got = read(&video, track, 4);
            assert_eq!(got.text, want.text, "{}", case.data);
            assert_eq!(got.miss.is_empty(), want.miss.is_empty(), "{}", case.data);
        }
    });
}

/// A volume that answers some reads, and then no more.
struct Leaves<'a> {
    file: &'a Vec<u8>,
    reads: AtomicUsize,
}

impl ReadAt for Leaves<'_> {
    fn read_at(&self, data: &mut [u8], offset: u64) -> io::Result<usize> {
        if self
            .reads
            .try_update(Ordering::Relaxed, Ordering::Relaxed, |left| {
                left.checked_sub(1)
            })
            .is_err()
        {
            return Err(io::Error::other("the server went away"));
        }
        self.file.read_at(data, offset)
    }
}

#[test]
fn a_read_that_fails_is_never_a_miss() {
    recorded::each("subtitles/tracks.jsonl", |case: Case| {
        let data = recorded::bytes(&case.data);
        if !Video::open(&data, case.size).is_ok_and(|video| {
            video
                .tracks
                .first()
                .is_some_and(|track| video.cues(track, 1).is_ok())
        }) {
            return;
        }
        let mut failed = 0;
        for reads in 0.. {
            let volume = Leaves {
                file: &data,
                reads: AtomicUsize::new(reads),
            };
            let read =
                Video::open(&volume, case.size).and_then(|video| video.cues(&video.tracks[0], 1));
            match read {
                Ok(_) => break,
                Err(Error::Read(error)) => assert_eq!(error.to_string(), "the server went away"),
                Err(error) => panic!("after {reads} reads: {error}"),
            }
            failed += 1;
        }
        assert!(failed >= 2, "only {failed} reads failed");
    });
}

fn boxed(name: &[u8; 4], data: &[&[u8]]) -> Vec<u8> {
    let data = data.concat();
    [&(data.len() as u32 + 8).to_be_bytes()[..], name, &data].concat()
}

fn words(values: &[u32]) -> Vec<u8> {
    values
        .iter()
        .flat_map(|value| value.to_be_bytes())
        .collect()
}

/// A text track of mp4 whose one entry of times stands for a number of samples.
fn samples(count: u32) -> Vec<u8> {
    let tables = boxed(
        b"stbl",
        &[
            &boxed(b"stsd", &[&words(&[0, 1]), &boxed(b"tx3g", &[])]),
            &boxed(b"stts", &[&words(&[0, 1, count, 1])]),
            &boxed(b"stsz", &[&words(&[0, 4, count])]),
            &boxed(b"stsc", &[&words(&[0, 1, 1, count, 1])]),
            &boxed(b"stco", &[&words(&[0, 1, 0])]),
        ],
    );
    let header = boxed(b"mdhd", &[&words(&[0, 0, 0, 1000, 0, 0])]);
    boxed(
        b"trak",
        &[&boxed(b"mdia", &[&header, &boxed(b"minf", &[&tables])])],
    )
}

fn mp4_of(tracks: &[Vec<u8>]) -> Vec<u8> {
    let tracks: Vec<&[u8]> = tracks.iter().map(Vec::as_slice).collect();
    [boxed(b"ftyp", &[b"isom"]), boxed(b"moov", &tracks)].concat()
}

#[test]
fn the_tracks_of_a_file_share_the_most_lines() {
    let data = mp4_of(&[
        samples(59_000),
        samples(59_000),
        samples(59_000),
        samples(60_001),
        samples(29_500),
    ]);
    let size = data.len() as i64;

    let video = Video::open(&data, size).expect("a video");

    let cues: Vec<usize> = video.tracks.iter().map(|track| track.cues).collect();
    assert_eq!(cues, [59_000, 59_000, 0, 0, 29_500]);
    assert!(
        matches!(video.tracks[2].miss, Some(Miss::Limit(_))),
        "{:?}",
        video.tracks[2].miss
    );
}

#[test]
fn a_file_with_too_many_tracks_is_a_miss() {
    let data = mp4_of(&vec![samples(0); 300]);
    let size = data.len() as i64;

    assert!(matches!(
        Video::open(&data, size),
        Err(Error::Miss(Miss::Limit(_)))
    ));
}

#[test]
fn an_index_of_a_gigabyte_is_a_miss() {
    let mut data = boxed(b"ftyp", &[b"isom"]);
    data.extend(words(&[1 << 30]));
    data.extend(b"moov");
    data.extend([0; 16]);

    assert!(matches!(
        Video::open(&data, 1 << 31),
        Err(Error::Miss(Miss::Limit(_)))
    ));
}
