// The choice of the subtitle rule of root plan 90. media-operator's command
// sidecar sets the track of the film with it, and the media browser marks that
// track on a movie's page. mpv's own choice follows the flags of the tracks, and
// real files often have wrong flags.
//
// A forced track translates the parts of the audio that are not in the
// audio's own language, so it belongs to the audio track. A full or SDH
// track belongs to the reader. The rule takes a full or SDH track in the
// order of the subtitle languages first. When no such track exists, it
// takes the forced track of the audio that plays, if a person in the
// household hears that language. Among tracks of the same role, a text
// track goes before an image track. A commentary track is the last choice,
// because its text follows the commentary audio and not the film. An empty
// track is never a choice.

use crate::language;

use super::preferences::{AUTO, AVOID, PREFER, Preferences};
use super::subtitle::{Classified, Role};

/// The track the rule chose, by its index in the list. `None` shows no
/// subtitles, and `Keep` sets nothing, so mpv's own choice stands.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Choice {
    Track(usize),
    None,
    Keep,
}

/// The track the rule chooses among the classified tracks of one file.
/// `audio` is the language of the audio track that plays.
pub fn choose(tracks: &[Classified], audio: &str, preferences: &Preferences) -> Choice {
    explain(tracks, audio, preferences).0
}

/// [`choose`], with the reason as a clause for a log line.
///
/// The reading languages are `subtitleLanguages`. A household that states
/// none reads the languages it hears, so `audioLanguages` take their place.
/// With neither list, the rule has no language to choose by, and mpv's own
/// choice stands.
pub fn explain(tracks: &[Classified], audio: &str, preferences: &Preferences) -> (Choice, String) {
    let reading = match preferences.subtitle_languages.is_empty() {
        true => &preferences.audio_languages,
        false => &preferences.subtitle_languages,
    };
    if reading.is_empty() {
        let reason = "neither subtitleLanguages nor audioLanguages names a language";
        return (Choice::Keep, reason.into());
    }
    let sdh = preferences.sdh.as_str();
    let forced = best(
        tracks,
        |language| language::same(language, audio),
        "",
        &[Role::Forced],
    );
    // In auto, audio in the household's first language needs only the
    // forced track that translates the rest of it.
    if preferences.subtitles == AUTO
        && preferences
            .audio_languages
            .first()
            .is_some_and(|first| language::same(audio, first))
    {
        return match forced {
            Some(pick) => (
                Choice::Track(pick),
                "it is the forced track of audio in the first audio language".into(),
            ),
            None => (
                Choice::None,
                "audio in the first audio language has no forced track".into(),
            ),
        };
    }
    let in_reading = |sdh: &str, roles: &[Role]| {
        reading.iter().find_map(|wanted| {
            let matches = |language: &str| language::same(language, wanted);
            best(tracks, matches, sdh, roles).map(|pick| (Choice::Track(pick), wanted))
        })
    };
    let readers = [Role::Full, Role::Sdh];
    if let Some((pick, wanted)) = in_reading(sdh, &readers) {
        let reason = format!("it ranks first of the full and SDH tracks in {wanted}");
        return (pick, reason);
    }
    if let Some(pick) = forced.filter(|_| {
        preferences
            .audio_languages
            .iter()
            .any(|wanted| language::same(audio, wanted))
    }) {
        let reason = "no full or SDH track is in a subtitle language, and it is the forced track of the audio";
        return (Choice::Track(pick), reason.into());
    }
    // A forced track in a language the household reads, under audio in
    // another language, translates less than the film needs. It still shows
    // some of the film's text, and a track flagged forced is often the full
    // translation of a foreign show with a wrong flag.
    if let Some((pick, wanted)) = in_reading("", &[Role::Forced]) {
        let reason = format!(
            "no full or SDH track is in a subtitle language, and it is the forced track in {wanted}"
        );
        return (pick, reason);
    }
    // A track that names no language is usually in the language of the
    // release. It is a better choice than none, and a commentary track in a
    // known language follows the commentary audio and not the film.
    if let Some(pick) = best(tracks, str::is_empty, sdh, &readers) {
        let reason = "no track is in a subtitle language, and it is a full or SDH track that names no language";
        return (Choice::Track(pick), reason.into());
    }
    if let Some((pick, wanted)) = in_reading("", &[Role::Commentary]) {
        let reason = format!(
            "no other track is in a subtitle language, and it is the commentary in {wanted}"
        );
        return (pick, reason);
    }
    let reason = "no track is in a subtitle language or names no language";
    (Choice::None, reason.into())
}

// The rank of the full and SDH roles under the sdh preference. The two rank
// the same with no preference.
fn rank(sdh: &str, role: Role) -> u8 {
    match (sdh, role) {
        (PREFER, Role::Sdh) | (AVOID, Role::Full) => 0,
        (PREFER | AVOID, _) => 1,
        _ => 0,
    }
}

// The first track whose language matches and whose role is one of the
// roles: by the rank of its role, then a text track before an image track,
// then the default flag, then track order. The display draws a text track
// in the house style and an image track as the disc made it, so a text
// track is the better pick when the role is the same. The role still
// outranks the kind, so with `sdh: prefer` an SDH image track goes before
// a full text track.
fn best(
    tracks: &[Classified],
    matches: impl Fn(&str) -> bool,
    sdh: &str,
    roles: &[Role],
) -> Option<usize> {
    tracks
        .iter()
        .enumerate()
        .filter(|(_, one)| roles.contains(&one.role) && matches(&one.language))
        .min_by_key(|(_, one)| {
            (
                rank(sdh, one.role),
                one.track.is_image(),
                !one.track.default,
            )
        })
        .map(|(index, _)| index)
}
