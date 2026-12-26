// The home page as one read. Every row of the page comes off the source
// here and nowhere else, so the read runs on a thread of its own and the
// page it answers is applied to the screen on a later frame.

use super::banner::{Banner, Title};
use super::rows::recommended;
use super::{Block, Row, Strip, rows, spread};
use crate::audience::Viewer;
use crate::catalog::draw::{self, Date};
use crate::catalog::pool::Kind;
use crate::catalog::{Query, Room, Source, rotation, season};
use crate::screens::{Item, reached};

/// Every row of the home page as one read answered them, with the date
/// the draw was seeded by.
#[derive(Debug)]
pub struct Page {
    /// The date the day's draw was seeded by.
    pub date: Date,
    /// The room the page was read for. The screen keeps it so a re-read of its
    /// own asks for the same people.
    pub room: Room,
    // Those people as the row's heading draws them, one per person in the
    // same order.
    pub viewers: Vec<Viewer>,
    /// The rows in the page's order, each one read, with no focus in any
    /// of them.
    pub blocks: Vec<Block>,
}

// The scope ends through `Drop`, including when one of its reads panics.
struct PageRead<'a> {
    source: &'a mut dyn Source,
}

impl<'a> PageRead<'a> {
    fn begin(source: &'a mut dyn Source) -> Self {
        source.begin_page_read();
        Self { source }
    }
}

impl Drop for PageRead<'_> {
    fn drop(&mut self) {
        self.source.end_page_read();
    }
}

/// Read every row of the home page on this date: the strips the day
/// chooses, which are its subgenres and its draw, then each strip, then the
/// order of the ones that hold anything, then the banner off the
/// strips. It touches no screen, so it runs wherever the caller puts
/// it.
///
/// Read every row of the page. `known` is everyone the browser knows, whose
/// recommendations count.
// `viewers` are the people at the screen, whom the continue-watching row and
// the strip of what somebody recommended are read for. An empty audience
// takes neither of those rows, neither a heading nor cards, and they are back
// with the next answer.
pub fn read(source: &mut dyn Source, today: Date, known: &[String], viewers: &[Viewer]) -> Page {
    let room = room_of(known, viewers);
    let people = &room.here;
    let scope = PageRead::begin(source);
    let source = &mut *scope.source;
    let seconds = today.seconds();
    let season = season::strips(&source.seasons(), &source.themes(), today);
    let remembered = source.remembered(today);
    let mut pool = source.pool(today);
    pool.retain(|candidate| remembered.leaves(candidate));
    let drawn = draw::draw(today, &pool);
    let mut chosen = rotation::strips(&source.themes(), today);
    chosen.extend(drawn.into_iter().map(|candidate| candidate.query));
    let mut blocks: Vec<Block> = rows(seconds, &room, remembered.strips(today), season, chosen)
        .into_iter()
        .filter(|row| !(people.is_empty() && row.personal()))
        .map(Block::new)
        .collect();
    // The released strip's items are in hand while the added strip reads,
    // because the added strip drops what the released strip shows, and the
    // released strip stands before it.
    for index in 0..blocks.len() {
        let released = released(&blocks);
        if let Block::Strip(strip) = &mut blocks[index] {
            strip.reread(source, seconds, &released, people, viewers);
        }
    }
    let mut blocks = spread::arrange(blocks);
    let reach = reached::Reaches::read(source, people);
    reach_rows(&mut blocks, &reach, people, viewers);
    let titles = titles(&blocks, source);
    if let Some(Block::Banner(banner)) = blocks
        .iter_mut()
        .find(|block| matches!(block, Block::Banner(_)))
    {
        banner.reread(titles);
    }
    Page {
        date: today,
        room,
        viewers: viewers.to_vec(),
        blocks,
    }
}

// The room of a read: the people at the screen are the viewers, by name.
fn room_of(known: &[String], viewers: &[Viewer]) -> Room {
    Room {
        here: viewers.iter().map(|viewer| viewer.name.clone()).collect(),
        known: known.to_vec(),
    }
}

/// The rows that are about the people at the screen, read alone, and how far
/// those people got in every film and series, which the other rows' posters
/// draw.
#[derive(Debug)]
pub struct RowRead {
    pub rows: Vec<Strip>,
    // Boxed, because the two maps would make every message the reader
    // thread sends as large as this one.
    pub reach: Box<reached::Reaches>,
}

/// Read the continue-watching row and the strip of what somebody recommended,
/// and the reach the other rows draw, for a change the progress store made. A
/// play can add, move, or remove a card of the first, and take a finished
/// title out of the second. It can move the bar or the faces of a film or a
/// series on any row, and it moves a card of no other row.
pub fn read_rows(source: &mut dyn Source, known: &[String], viewers: &[Viewer]) -> RowRead {
    let room = room_of(known, viewers);
    let people = &room.here;
    let reach = Box::new(reached::Reaches::read(source, people));
    let mut blocks: Vec<Block> = [Row::Continue, recommended(&room)]
        .into_iter()
        .map(|row| {
            let mut strip = Strip::new(row);
            strip.reread(source, 0, &[], people, viewers);
            Block::Strip(strip)
        })
        .collect();
    reach_rows(&mut blocks, &reach, people, viewers);
    let rows = blocks
        .into_iter()
        .filter_map(|block| match block {
            Block::Strip(strip) => Some(strip),
            Block::Banner(_) => None,
        })
        .collect();
    RowRead { rows, reach }
}

/// Hang how far the audience got on the films and series of every row but
/// the continue-watching row, whose cards carry the play they resume.
pub fn reach_rows(
    blocks: &mut [Block],
    reach: &reached::Reaches,
    people: &[String],
    viewers: &[Viewer],
) {
    for block in blocks {
        if let Block::Strip(strip) = block
            && strip.row != Row::Continue
        {
            reached::fill(&mut strip.items, reach, people, viewers);
        }
    }
}

// The items of the released strip, or nothing until it is read.
fn released(blocks: &[Block]) -> Vec<Item> {
    blocks
        .iter()
        .filter_map(Block::strip)
        .find(|strip| matches!(strip.row, Row::Query(Query::Released { .. })))
        .map(|strip| strip.items.clone())
        .unwrap_or_default()
}

// The banner's titles from the season's strip, then the drawn strips, then
// the two recency strips, then the subgenres. The banner is read after the
// strips because it holds one title from each of them. It has fewer places
// than the page has strips, so the subgenres come last and take the ones that
// are left. The continue-watching row feeds the banner nothing, because a
// work the audience already started is not one to introduce. The strip of
// what somebody recommended feeds it nothing, because nothing there would say
// who did. The episodes of a season feed it nothing either, because the
// banner shows an episode as its series, and nothing there would say what the
// series has to do with the season. The strips for the people who died lately
// feed it nothing for the same reason.
fn titles(blocks: &[Block], source: &mut dyn Source) -> Vec<Title> {
    let strips: Vec<&Strip> = blocks.iter().filter_map(Block::strip).collect();
    let (recency, drawn): (Vec<&Strip>, Vec<&Strip>) = strips
        .into_iter()
        .filter(|strip| {
            !matches!(
                strip.row,
                Row::Continue
                    | Row::Libraries
                    | Row::Genres
                    | Row::Subgenres
                    | Row::Franchises
                    | Row::Query(
                        Query::SeasonEpisodes { .. }
                            | Query::Recommended { .. }
                            | Query::InMemoriam { .. }
                            | Query::Remembered { .. }
                    )
            )
        })
        .partition(|strip| strip.row.recency());
    let (subgenres, drawn): (Vec<&Strip>, Vec<&Strip>) = drawn
        .into_iter()
        .partition(|strip| strip.row.kind() == Some(Kind::Subgenre));
    Banner::read(drawn.into_iter().chain(recency).chain(subgenres), source)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::{SeriesReach, Slot};

    const SHOWS: &str = "screening/shows";
    const SHOW: &str = "series:1";

    // A strip of this row that holds one poster of the show.
    fn holding_the_show(row: Row) -> Block {
        holding_the_show_played(row, None)
    }

    // The same strip, where the poster carries the one play a card of the
    // continue-watching row resumes.
    fn holding_the_show_played(row: Row, progress: Option<crate::catalog::Played>) -> Block {
        let mut strip = Strip::new(row);
        let query = Query::studio("A Network");
        let slot = Slot {
            library: SHOWS.into(),
            kind: "series".into(),
            id: SHOW.into(),
            ..Slot::default()
        };
        let mut item = Item::of(&query, slot);
        item.progress = progress;
        strip.items = vec![item];
        Block::Strip(strip)
    }

    #[test]
    fn the_strips_that_need_their_heading_feed_the_banner_nothing() {
        let today = Date {
            year: 2026,
            month: 12,
            day: 9,
        };
        let theirs = Query::Remembered {
            library: "screening/films".into(),
            path: ".contributors/Ada Example".into(),
        };
        let another = Query::Anniversaries { today };
        let fed = |query: Query| {
            let film = Slot {
                kind: "movies".into(),
                id: "movie:sample:0001".into(),
                ..Slot::default()
            };
            let mut strip = Strip::new(Row::Query(query.clone()));
            strip.items = vec![Item::of(&query, film)];
            titles(&[Block::Strip(strip)], &mut crate::sample::Catalog).len()
        };

        assert_eq!(fed(another), 1);
        assert_eq!(fed(Query::InMemoriam { today }), 0);
        assert_eq!(fed(theirs), 0);
        assert_eq!(
            fed(Query::Recommended {
                room: Room::default()
            }),
            0
        );
    }

    // The banner has fewer places than the page has strips, and the newest
    // titles keep theirs.
    #[test]
    fn the_subgenres_feed_the_banner_after_every_other_strip() {
        let holding = |query: Query, id: &str| {
            let film = Slot {
                kind: "movies".into(),
                id: id.into(),
                ..Slot::default()
            };
            let mut strip = Strip::new(Row::Query(query.clone()));
            strip.items = vec![Item::of(&query, film)];
            Block::Strip(strip)
        };
        let subgenre = Query::Subgenre {
            theme: Default::default(),
            sort: Default::default(),
        };
        let added = Query::Added {
            fold: crate::catalog::Fold::Titles,
        };
        let blocks = [
            holding(subgenre, "movie:sample:0001"),
            holding(added, "movie:sample:0002"),
        ];

        let titles = titles(&blocks, &mut crate::sample::Catalog);

        let ids: Vec<&str> = titles.iter().map(|title| title.item.id.as_str()).collect();
        assert_eq!(ids, ["movie:sample:0002", "movie:sample:0001"]);
    }

    // Two people a quarter and halfway through the show.
    fn started() -> reached::Reaches {
        let reach = SeriesReach {
            people: vec![
                ("first".into(), [((1, 1), 0.5)].into()),
                ("second".into(), [((1, 1), 0.25)].into()),
            ],
            held: [(1, 1)].into(),
        };
        reached::Reaches {
            series: std::sync::Arc::new([((SHOWS.into(), SHOW.into()), reach)].into()),
            ..reached::Reaches::default()
        }
    }

    fn room() -> (Vec<String>, Vec<Viewer>) {
        let people = vec!["first".to_string(), "second".to_string()];
        let viewers = people
            .iter()
            .map(|name| Viewer {
                name: name.clone(),
                letter: name[..1].to_uppercase(),
            })
            .collect();
        (people, viewers)
    }

    // A series poster on a drawn row carries how far the room got in the
    // whole series, and the faces of the room.
    #[test]
    fn a_series_poster_on_a_drawn_row_draws_its_bar_and_the_faces_of_the_room() {
        let mut blocks = vec![holding_the_show(Row::Query(Query::studio("A Network")))];
        let (people, viewers) = room();

        reach_rows(&mut blocks, &started(), &people, &viewers);

        let item = &blocks[0].strip().expect("a strip").items[0];
        assert_eq!(item.reached.share, Some(0.25));
        assert_eq!(item.reached.faces, viewers);
    }

    // A card of the continue-watching row keeps the bar of the one play it
    // resumes, and draws no faces.
    #[test]
    fn a_card_of_the_continue_watching_row_keeps_the_bar_of_its_one_play() {
        let played = crate::catalog::Played {
            position: 900,
            duration: 1_200,
        };
        let mut blocks = vec![holding_the_show_played(Row::Continue, Some(played))];
        let (people, viewers) = room();

        reach_rows(&mut blocks, &started(), &people, &viewers);

        let item = &blocks[0].strip().expect("a strip").items[0];
        assert_eq!(crate::views::Card::watched(item), Some(0.75));
        assert!(item.reached.faces.is_empty());
    }
}
