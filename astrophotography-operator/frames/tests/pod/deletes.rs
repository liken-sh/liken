//! A delete takes one centering frame out of the outbox, and never another
//! file. Each test has files that a wrong delete would reach, and checks that
//! they're still there.

use std::fs;
use std::os::unix::fs::symlink;

use crate::{PlateSolver, Pod, message};

async fn delete(pod: &mut Pod, frame_id: &str) -> String {
    let request = message(&format!("DELETE /centering/{frame_id} HTTP/1.1"), "");
    let answer = pod.ask(&request).await;
    answer.first.split(' ').nth(1).unwrap().to_string()
}

/// The path is one of the outbox, and the directory that it ends in isn't.
#[tokio::test]
async fn a_centering_directory_that_is_a_link_is_not_entered() {
    let mut pod = Pod::outbox(PlateSolver::Away).await;
    pod.write("east-main/east-tonight/m42/0f3a.fits");
    symlink("m42", pod.file("east-main/east-tonight/_centering")).unwrap();
    assert_eq!(delete(&mut pod, "0f3a").await, "404");
    assert!(pod.file("east-main/east-tonight/m42/0f3a.fits").exists());
}

#[tokio::test]
async fn a_link_out_of_the_outbox_is_not_followed() {
    let mut pod = Pod::outbox(PlateSolver::Away).await;
    let archive = pod.directory().join("archive");
    let camera = archive.join("east-tonight/_centering");
    fs::create_dir_all(&camera).unwrap();
    fs::write(camera.join("0f3a.fits"), "").unwrap();
    fs::create_dir(pod.file("west-main")).unwrap();
    // A link in the place of a camera, and one in the place of a reservation.
    symlink(&archive, pod.file("east-main")).unwrap();
    symlink(
        archive.join("east-tonight"),
        pod.file("west-main/west-tonight"),
    )
    .unwrap();
    assert_eq!(delete(&mut pod, "0f3a").await, "404");
    assert!(camera.join("0f3a.fits").exists());
}

/// The delete takes away the name, and not the file that it points at.
#[tokio::test]
async fn a_centering_frame_that_is_a_link_leaves_its_file() {
    let mut pod = Pod::outbox(PlateSolver::Away).await;
    pod.write("east-main/east-tonight/m42/M42_0001.fits");
    pod.write("east-main/east-tonight/_centering/1b2c.fits");
    let link = pod.file("east-main/east-tonight/_centering/0f3a.fits");
    symlink("../m42/M42_0001.fits", &link).unwrap();
    assert_eq!(delete(&mut pod, "0f3a").await, "204");
    assert!(fs::symlink_metadata(link).is_err());
    assert!(
        pod.file("east-main/east-tonight/m42/M42_0001.fits")
            .exists()
    );
    assert!(
        pod.file("east-main/east-tonight/_centering/1b2c.fits")
            .exists()
    );
}

#[tokio::test]
async fn a_directory_with_the_name_of_a_frame_is_not_deleted() {
    let mut pod = Pod::outbox(PlateSolver::Away).await;
    pod.write("east-main/east-tonight/_centering/0f3a.fits/M42_0001.fits");
    assert_eq!(delete(&mut pod, "0f3a").await, "500");
    let inside = "east-main/east-tonight/_centering/0f3a.fits/M42_0001.fits";
    assert!(pod.file(inside).exists());
}

/// One of the names would also end the path early for the kernel.
#[tokio::test]
async fn a_frame_id_that_is_a_path_reaches_no_file() {
    for frame_id in [
        "",
        ".",
        "..",
        "../m42/M42_0001",
        "%2e%2e%2Fm42%2FM42_0001",
        "0f3a.fits%00",
        "a/../0f3a",
    ] {
        let mut pod = Pod::outbox(PlateSolver::Away).await;
        pod.write("east-main/east-tonight/m42/M42_0001.fits");
        pod.write("east-main/east-tonight/_centering/0f3a.fits");
        assert_eq!(delete(&mut pod, frame_id).await, "400", "{frame_id:?}");
        assert!(
            pod.file("east-main/east-tonight/m42/M42_0001.fits")
                .exists()
        );
        assert!(
            pod.file("east-main/east-tonight/_centering/0f3a.fits")
                .exists()
        );
    }
}

/// The frames of the list are promoted, and a link could name a file of
/// another volume.
#[tokio::test]
async fn the_list_of_frames_does_not_follow_a_link() {
    let mut pod = Pod::outbox(PlateSolver::Away).await;
    pod.write("east-main/east-tonight/m42/M42_0001.fits");
    symlink("m42", pod.file("east-main/east-tonight/m31")).unwrap();
    let answer = pod.ask(&message("GET /outbox HTTP/1.1", "")).await;
    let frames = &answer.json()["frames"];
    assert_eq!(
        frames,
        &serde_json::json!(["east-main/east-tonight/m42/M42_0001.fits"])
    );
}
