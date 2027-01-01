//! The objects of a studio in the Kubernetes API, as the screen's programs read and
//! write them.
//!
//! Every type keeps the fields that it doesn't know in `other`, and writes them back.
//! So a program that is older than the CRD changes a list, such as the takes of a
//! [`Song`], and loses nothing in it. As in the Go types, a field that the object
//! doesn't have is zero, and most fields that are zero are left out.
//!
//! ```
//! use recording::{Object, Song};
//!
//! let mut song: Song = serde_json::from_str(r#"{
//!     "metadata": {"name": "a-song"},
//!     "spec": {"recorder": "practice", "sampleRate": 48000,
//!              "layers": [{"id": "l1", "name": "Bass", "muted": false, "soloed": false, "color": "red"}]}
//! }"#).unwrap();
//! song.spec.layers[0].muted = true;
//! let written = serde_json::to_value(&song.spec.layers).unwrap();
//! assert_eq!(written[0]["color"], "red");
//! assert_eq!(Song::path("music", "a-song"), "/apis/recording.liken.sh/v1alpha1/namespaces/music/songs/a-song");
//! ```

mod clock;
mod condition;
mod json;
mod metadata;
mod midi;
mod mixer;
mod recorder;
mod session;
mod snapshot;
mod song;
mod studio;

pub use clock::{
    Clock, ClockStatus, LastStart, Learn, Listen, Loop, LoopBegin, Tempo, USUAL_TEMPO,
};
pub use condition::{Condition, ConditionStatus, Conditions};
pub use json::{Unknown, number};
pub use metadata::{Metadata, Object};
pub use midi::{
    Form, MidiClock, MidiClockSpec, MidiClockStatus, Pattern, Plays, SentByItself, Sequencer,
    SequencerSpec, SequencerStatus, Sound, Synthesizer, SynthesizerPart, SynthesizerStatus,
};
pub use mixer::{
    AuxInput, Behringer, BehringerStatus, CommandResult, Mixer, MixerCommands, MixerInput,
    MixerResults, MixerSpec, MixerStatus, MuteCommand, Preamp, SelectedSourceObject, UsbChannel,
};
pub use recorder::{
    Chords, ChordsModel, Layers, Live, PadKey, Pads, PlayAlong, PlayAlongModel, PlayAlongPart,
    PlayAlongStatus, Recorder, RecorderSpec, RecorderStatus, Screen, SequencerListener, Tuner,
};
pub use session::{
    Archive, Backing, BackingOf, Channels, ClockOf, Failure, Marker, Phase, PodNotes, Recording,
    RecordingSpec, RecordingStatus, SavedChords, SecondRecorder, TempoChange, Volume, Without,
};
pub use snapshot::{
    BackingSource, ChordInput, Group, NumberedChannel, Part, Port, RecordedInstrument, Snapshot,
    Track,
};
pub use song::{
    Break, Click, Grid, Layer, Section, Song, SongArchive, SongRecording, SongSpec, SongStatus,
    Take, TakeChord, TakeChords, TakeRecording,
};
pub use studio::{
    BackingChannel, BackingTrack, BackingTrackStatus, Capture, ChannelStatus, GroupChannels,
    Instrument, InstrumentPort, InstrumentReturn, InstrumentStatus, Playback, PlaybackStatus,
    PlayedFrom, PortSelector, SelectedSource, SourceEntry, SourceSelector, SourceStatus, Studio,
    StudioSpec, StudioStatus,
};
