//! Somebody leaves a song whose changes aren't written yet, and opens it again or names it in the
//! list. It is still the same song, with the same changes in the same order.

use super::*;
use crate::keys::ESC;

const C: u16 = 46;

impl Evening {
    /// Leaves the song, and selects it in the list.
    pub(super) fn go_to_the_list(&mut self) {
        for code in [ESC, ENTER, DOWN] {
            self.press(code);
            self.turn();
        }
        assert_eq!(self.pages.id(), "songs");
    }

    fn somebody_else_writes_the_title(&mut self) {
        self.desk.api.edit::<Song>("music", NAME, |song| {
            song["spec"]["title"] = json!("Evening");
        });
        self.watch();
        self.turn();
    }

    pub(super) fn open_again(&mut self) {
        self.go_to_the_list();
        self.press(ENTER);
    }
}

#[tokio::test(start_paused = true)]
async fn the_last_name_is_the_one_that_stays() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.wait(2).await;
    evening.name(&[A]);
    evening.wait(20).await;
    evening.open_again();
    evening.name(&[B, C]);
    evening.wait(2).await;
    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(told(&evening.stored()), "Morning / guitarabc / ");
    assert_eq!(
        told(&evening.pages.opened().view()),
        "Morning / guitarabc / "
    );
    assert_eq!(evening.told(), "");
}

/// The take has to land, but the song isn't open any more.
#[tokio::test(start_paused = true)]
async fn what_somebody_types_after_opening_the_song_again_waits_too() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.wait(2).await;
    evening.open_again();
    evening.name_the_layer();
    evening.press(F);
    evening.wait(60).await;
    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(evening.stored().spec.takes[0].at, 4800);
    assert_eq!(told(&evening.stored()), "Morning / guitarab / A");
}

#[tokio::test(start_paused = true)]
async fn a_title_from_the_list_waits_for_the_take_too() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.wait(2).await;
    evening.go_to_the_list();
    evening.name(&[A, B]);
    evening.wait(60).await;
    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(evening.stored().spec.takes[0].at, 4800);
    assert_eq!(told(&evening.stored()), "Morningab / guitar / ");
}

/// Somebody else named the song while the title waited in the list.
#[tokio::test(start_paused = true)]
async fn a_late_title_does_not_replace_one_that_somebody_else_wrote() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.go_to_the_list();
    evening.name(&[A, B]);
    evening.wait(60).await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["title"] = json!("Evening");
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(told(&evening.stored()), "Evening / guitar / ");
    let complaint = "Name not saved: somebody else changed it";
    assert_eq!(evening.told(), complaint);
}

/// The API server takes no writes, but the watch shows what somebody else wrote. The title from the
/// list is newer than that.
#[tokio::test(start_paused = true)]
async fn a_title_from_the_list_replaces_one_that_the_list_showed() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.go_to_the_list();
    evening.somebody_else_writes_the_title();
    evening.name(&[A, B]);
    evening.wait(60).await;
    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(evening.stored().spec.takes[0].at, 4800);
    assert_eq!(told(&evening.stored()), "Eveningab / guitar / ");
}

/// The first title is older than the one of somebody else, and the second one is newer.
#[tokio::test(start_paused = true)]
async fn only_the_title_from_before_somebody_else_wrote_one_is_dropped() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.go_to_the_list();
    evening.name(&[A]);
    evening.wait(2).await;
    evening.somebody_else_writes_the_title();
    evening.name(&[B]);
    evening.wait(60).await;
    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(told(&evening.stored()), "Morningab / guitar / ");
}

/// Somebody deleted the song and made another one with its name.
#[tokio::test(start_paused = true)]
async fn another_song_with_the_same_name_doesnt_get_the_changes() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.name(&[A]);
    evening.desk.api.delete::<Song>("music", NAME);
    let mut other = practice();
    other.spec.title = "Evening".into();
    evening.desk.api.put::<Song>(other);
    evening.go_to_the_list();
    evening.watch();
    for code in [DOWN, ENTER] {
        evening.press(code);
        evening.turn();
    }
    assert_eq!(told(&evening.pages.opened().view()), "Evening / guitar / ");
}
