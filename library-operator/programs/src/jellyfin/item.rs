//! What Jellyfin says about a title, a person, and the progress of a person in a title.

use std::collections::BTreeMap;
use std::sync::Arc;

use serde::{Deserialize, Deserializer, Serialize};

/// Jellyfin's id of an item. The index has one id under several keys.
pub type ItemId = Arc<str>;

/// The id of a work at each provider, by the provider's name in lower case. An episode has the ids
/// of its series.
pub type Aliases = BTreeMap<String, String>;

/// Jellyfin counts a position in ticks of 100 nanoseconds, and the store in seconds.
const TICKS: i64 = 10_000_000;

pub fn ticks(seconds: i64) -> i64 {
    seconds.max(0).saturating_mul(TICKS)
}

/// Rounds down, so that no position is past where the person was.
pub fn seconds(ticks: i64) -> i64 {
    ticks.max(0) / TICKS
}

/// Reads null as the empty value. Jellyfin writes null for an id that it doesn't know.
fn null_is_empty<'de, D, T>(from: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::<T>::deserialize(from)?.unwrap_or_default())
}

/// One user of the server. The name is that of the Person.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Eq)]
#[serde(default, rename_all = "PascalCase")]
pub struct User {
    #[serde(deserialize_with = "null_is_empty")]
    pub name: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub id: String,
}

/// One item. A file of several episodes is one item, from `index_number` to `index_number_end`, and
/// an item of one episode has no end. Only the list of a user has user data.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Eq)]
#[serde(default, rename_all = "PascalCase")]
pub struct Item {
    #[serde(deserialize_with = "null_is_empty")]
    pub id: String,
    #[serde(rename = "Type", deserialize_with = "null_is_empty")]
    pub(super) kind: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub(super) provider_ids: BTreeMap<String, Option<String>>,
    #[serde(deserialize_with = "null_is_empty")]
    pub series_id: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub parent_index_number: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub index_number: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub index_number_end: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub run_time_ticks: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub user_data: UserData,
}

/// The kinds of items that the role reads.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    Movie,
    Series,
    Episode,
    Other,
}

impl Kind {
    /// Reads Jellyfin's word, in any case.
    pub fn of(word: &str) -> Self {
        let kinds = [
            ("Movie", Kind::Movie),
            ("Series", Kind::Series),
            ("Episode", Kind::Episode),
        ];
        kinds
            .into_iter()
            .find(|(name, _)| name.eq_ignore_ascii_case(word))
            .map_or(Kind::Other, |(_, kind)| kind)
    }
}

impl Item {
    pub fn kind(&self) -> Kind {
        Kind::of(&self.kind)
    }

    /// Returns the ids that say something.
    pub fn aliases(&self) -> Aliases {
        aliases(
            self.provider_ids
                .iter()
                .map(|(provider, id)| (provider.as_str(), id.as_deref().unwrap_or_default())),
        )
    }
}

/// Writes the names of the providers as the catalog does, and leaves out each empty id.
pub fn aliases<'a>(ids: impl IntoIterator<Item = (&'a str, &'a str)>) -> Aliases {
    ids.into_iter()
        .filter(|(_, id)| !id.is_empty())
        .map(|(provider, id)| (provider.to_lowercase(), id.to_string()))
        .collect()
}

/// A person's progress in one item, as Jellyfin has it.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Eq)]
#[serde(default, rename_all = "PascalCase")]
pub struct UserData {
    #[serde(deserialize_with = "null_is_empty")]
    pub playback_position_ticks: i64,
    #[serde(deserialize_with = "null_is_empty")]
    pub played: bool,
    /// Empty for an item that the person never played.
    #[serde(deserialize_with = "null_is_empty")]
    pub last_played_date: String,
}

/// What a write changes. Jellyfin keeps what a write doesn't name, so a person who sees a part of a
/// finished film again keeps it as played.
#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "PascalCase")]
pub struct Update {
    pub playback_position_ticks: i64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub played: Option<bool>,
    pub last_played_date: String,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_tick_is_a_ten_millionth_of_a_second() {
        for (given, want) in [(0, 0), (1, 10_000_000), (5400, 54_000_000_000), (-5, 0)] {
            assert_eq!(ticks(given), want);
        }
        for (given, want) in [(0, 0), (9_999_999, 0), (10_000_000, 1), (-10_000_000, 0)] {
            assert_eq!(seconds(given), want);
        }
    }

    #[test]
    fn an_item_of_several_episodes_has_its_last_one() {
        let text = r#"{"Name":"The Long Way Down","Id":"item-double","RunTimeTicks":26400000000,"IndexNumber":10,
            "IndexNumberEnd":11,"ParentIndexNumber":4,"Type":"episode","SeriesId":"item-series",
            "ProviderIds":{"Tvdb":"9001","Imdb":null,"Tmdb":""},"UserData":null}"#;
        let item: Item = serde_json::from_str(text).unwrap();
        assert_eq!(item.kind(), Kind::Episode);
        assert_eq!(
            item.aliases(),
            Aliases::from([("tvdb".to_string(), "9001".to_string())])
        );
        assert_eq!(
            (
                item.parent_index_number,
                item.index_number,
                item.index_number_end
            ),
            (4, 10, 11)
        );
        assert_eq!(
            (item.series_id.as_str(), seconds(item.run_time_ticks)),
            ("item-series", 2640)
        );
        assert_eq!(item.user_data, UserData::default());
    }
}
