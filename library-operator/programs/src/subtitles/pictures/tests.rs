use std::collections::BTreeMap;

use serde::Deserialize;

use super::packets::{self, Packet};
use super::pgs::Pgs;
use super::vobsub::VobSub;
use super::windows::{self, Stream};
use super::*;
use crate::recorded;

#[derive(Debug, Deserialize, PartialEq)]
struct Shown {
    top: i64,
    lines: Vec<(i64, i64)>,
}

#[derive(Deserialize)]
struct Case {
    codec: String,
    packets: Vec<String>,
    /// The pictures after each packet, and those of the end.
    pictures: Vec<Vec<Shown>>,
}

fn shown(pictures: impl IntoIterator<Item = Picture>) -> Vec<Shown> {
    let shown = |picture: Picture| Shown {
        top: picture.top,
        lines: picture
            .lines
            .iter()
            .map(|line| (line.start, line.end))
            .collect(),
    };
    pictures.into_iter().map(shown).collect()
}

#[test]
fn a_packet_has_the_pictures_that_were_recorded() {
    recorded::each("subtitles/pictures.jsonl", |case: Case| {
        let packets: Vec<Vec<u8>> = case
            .packets
            .iter()
            .map(|packet| recorded::bytes(packet))
            .collect();
        let mut got: Vec<Vec<Shown>> = Vec::new();
        if case.codec == windows::PGS {
            let mut decoder = Pgs::default();
            got.extend(packets.iter().map(|packet| shown(decoder.decode(packet))));
            got.push(shown(decoder.finish()));
        } else {
            let mut decoder = VobSub::new(300);
            got.extend(packets.iter().map(|packet| shown(decoder.decode(packet))));
            got.push(Vec::new());
        }
        assert_eq!(got, case.pictures, "{} {:?}", case.codec, case.packets);
    });
}

#[derive(Deserialize)]
struct Format {
    codec: String,
    height: i64,
}

#[derive(Debug, Deserialize, PartialEq)]
struct Numbers {
    canvas_height: i64,
    line_height: i64,
    ink_bottom: i64,
}

#[derive(Deserialize)]
struct Title {
    streams: Vec<Format>,
    duration: f64,
    /// What ffprobe wrote of each window.
    answers: Vec<String>,
    starts: Vec<f64>,
    /// How many packets of each window were read.
    read: Vec<usize>,
    failed: bool,
    numbers: Vec<Option<Numbers>>,
}

#[test]
fn the_streams_of_a_title_have_the_numbers_that_were_recorded() {
    recorded::each("subtitles/measurements.jsonl", |case: Title| {
        let streams = case
            .streams
            .iter()
            .zip(0..)
            .filter_map(|(stream, at)| Some((at, Stream::of(&stream.codec, stream.height)?)));
        let (mut starts, mut read) = (Vec::new(), Vec::new());

        let measured = windows::measure(streams.collect(), case.duration, &mut |start, each| {
            let answer = &case.answers[starts.len()];
            starts.push(start);
            let mut taken = 0;
            let result = packets::read(answer.as_bytes(), &mut |packet: Packet| {
                taken += 1;
                each(packet)
            });
            read.push(taken);
            result.map(drop).map_err(|error| error.to_string())
        });

        assert_eq!(starts, case.starts);
        assert_eq!(read, case.read);
        assert_eq!(measured.is_err(), case.failed, "{:?}", measured);
        let Ok(measured) = measured else { return };
        let numbers = |one: Measurement| Numbers {
            canvas_height: one.canvas_height,
            line_height: one.line_height,
            ink_bottom: one.ink_bottom,
        };
        let got: BTreeMap<i64, Option<Numbers>> = measured
            .into_iter()
            .map(|(at, one)| (at, one.map(numbers)))
            .collect();
        for (at, want) in case.numbers.iter().enumerate() {
            assert_eq!(
                got.get(&(at as i64)).and_then(Option::as_ref),
                want.as_ref(),
                "stream {at}"
            );
        }
    });
}

#[derive(Deserialize)]
struct Dump {
    dump: String,
    data: Option<String>,
    held: bool,
}

#[test]
fn a_dump_has_the_bytes_that_were_recorded() {
    recorded::each("subtitles/dumps.jsonl", |case: Dump| {
        let packet: Packet =
            serde_json::from_value(serde_json::json!({ "data": case.dump })).expect("a packet");
        let want = case
            .held
            .then(|| recorded::bytes(&case.data.unwrap_or_default()));
        assert_eq!(packet.data, want, "{:?}", case.dump);
    });
}
