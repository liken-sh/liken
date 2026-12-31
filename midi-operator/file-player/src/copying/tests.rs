use super::*;

const SECOND: Time = 1_000 * MILLISECOND;

#[test]
fn a_copy_ends_after_a_second_without_a_change() {
    let mut copying = Copying::default();
    assert!(!copying.ends(SECOND) && copying.left(SECOND).is_none());
    copying.goes_on(2 * SECOND);
    copying.goes_on(2 * SECOND + SECOND / 2);
    assert_eq!(copying.left(3 * SECOND), Some(Duration::from_millis(500)));
    assert!(!copying.ends(3 * SECOND));
    assert!(copying.ends(3 * SECOND + SECOND / 2));
    assert!(!copying.ends(9 * SECOND), "it ended before");
}

#[test]
fn a_copy_that_never_ends_is_read_after_ten_seconds() {
    let mut copying = Copying::default();
    let changes = (0..).map(|tenth| 5 * SECOND + tenth * SECOND / 10);
    let ended = changes.take(300).find(|&now| {
        let ends = copying.ends(now);
        copying.goes_on(now);
        ends
    });
    assert_eq!(ended, Some(15 * SECOND));
}
