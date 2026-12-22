//! Finds the stars of synthetic frames, whose stars are known.

mod field;

use std::path::Path;

use field::frame::{Frame, header};
use plate_solver::failure::Failure;
use plate_solver::stars::{Answer, Question, Star, answer};
use tempfile::TempDir;

fn ask(directory: &TempDir, frame: &str) -> Result<Answer, Failure> {
    let frame = frame.into();
    answer(directory.path(), &Question { frame })
}

/// The median width of the stars of a frame that has some.
fn width(answer: &Answer) -> f64 {
    answer.median_fwhm.expect("the frame has no width")
}

/// Stars on a loose grid, so that none is near another. The spacing puts
/// some on the edges between the tiles that the server searches.
fn scattered(width: usize, height: usize, flux: f64) -> Vec<Star> {
    let mut next = field::random(5);
    let mut stars = Vec::new();
    for y in (64..height - 40).step_by(80) {
        for x in (64..width - 40).step_by(80) {
            let (x, y) = (x as f64 + next() * 8.0 - 4.0, y as f64 + next() * 8.0 - 4.0);
            let flux = flux * (1.0 + 4.0 * next());
            stars.push(Star { x, y, flux });
        }
    }
    stars
}

/// Asserts that an answer has these stars, each one once, within a
/// twentieth of a pixel. The detector sums only the pixels that stand out, so it
/// leaves out up to 40 percent of the light.
fn assert_stars(answer: &Answer, want: &[Star], name: &str) {
    assert_eq!(answer.found, want.len(), "{name}");
    assert_eq!(answer.stars.len(), want.len(), "{name}");
    for star in want {
        let near = |found: &&Star| (found.x - star.x).hypot(found.y - star.y) < 0.05;
        let found = answer.stars.iter().find(near);
        let found = found.unwrap_or_else(|| panic!("{name}: {star:?} was not found"));
        assert!(
            (0.6..1.05).contains(&(found.flux / star.flux)),
            "{name}: {found:?}, want {star:?}"
        );
    }
}

#[test]
fn each_format_has_the_same_stars() {
    let directory = TempDir::new().unwrap();
    let stars = scattered(640, 480, 1e5);
    let frame = Frame::new(640, 480).with_stars(&stars, 4.0);
    for bitpix in [16, 32, 64, -32, -64] {
        let name = format!("{bitpix}.fits");
        frame.write(&directory.path().join(&name), bitpix);
        let answer = ask(&directory, &name).unwrap();
        assert_eq!((answer.width, answer.height), (640, 480));
        assert_stars(&answer, &stars, &name);
        assert!(answer.stars.is_sorted_by(|a, b| a.flux >= b.flux));
        assert!(
            (width(&answer) - 4.0).abs() < 0.1,
            "{name}: {:?}",
            answer.median_fwhm
        );
    }
}

#[test]
fn a_frame_of_many_tiles_has_each_star_once() {
    let directory = TempDir::new().unwrap();
    let stars = scattered(2200, 1100, 1e5);
    let frame = Frame::new(2200, 1100).with_stars(&stars, 3.0);
    frame.write(&directory.path().join("wide.fits"), 16);
    assert_stars(&ask(&directory, "wide.fits").unwrap(), &stars, "wide.fits");
}

#[test]
fn the_width_is_that_of_the_stars() {
    let directory = TempDir::new().unwrap();
    for fwhm in [2.0, 3.0, 5.0, 8.0, 14.0] {
        let stars = scattered(640, 480, 3e4 * fwhm * fwhm);
        let frame = Frame::new(640, 480).with_stars(&stars, fwhm);
        frame.write(&directory.path().join("frame.fits"), 16);
        let found = width(&ask(&directory, "frame.fits").unwrap());
        assert!((found / fwhm - 1.0).abs() < 0.05, "{found}, want {fwhm}");
    }
}

/// The median width of rings with this radius, that are 80 pixels apart or
/// more.
fn ring_width(radius: f64, seeing: f64, light: f64) -> Option<f64> {
    let directory = TempDir::new().unwrap();
    let mut stars = scattered(960, 640, 0.0);
    stars.retain(|star| (star.x as i64 / 80 + star.y as i64 / 80) % 2 == 0);
    for star in &mut stars {
        // The ring has this much light in each pixel.
        star.flux = light * std::f64::consts::PI * 0.84 * radius * radius;
    }
    let frame = Frame::new(960, 640).with_rings(&stars, radius, seeing);
    frame.write(&directory.path().join("frame.fits"), 16);
    ask(&directory, "frame.fits").unwrap().median_fwhm
}

/// A telescope with a mirror in the middle of its opening makes a ring of a
/// star that is out of focus. An autofocus moves toward the smallest width,
/// so the pieces of a ring must never pass for sharp stars.
#[test]
fn a_ring_is_as_wide_as_its_outline() {
    for seeing in [0.0, 2.5, 4.0] {
        let mut last = 0.0;
        for radius in [6.0, 8.0, 10.0, 12.0] {
            let found = ring_width(radius, seeing, 150.0);
            let found = found.unwrap_or_else(|| panic!("{radius}, {seeing}: no width"));
            assert!(
                (0.85..1.2).contains(&(found / (2.0 * radius))),
                "a radius of {radius} with a seeing of {seeing} is {found} wide"
            );
            assert!(found > last, "{found} after {last}");
            last = found;
        }
    }
}

/// The detector finds only some of the rings that are this large or this
/// faint, or only the noise on them.
#[test]
fn a_ring_that_is_hard_to_find_has_no_width_or_a_wide_one() {
    for seeing in [0.0, 2.5, 4.0] {
        for (radius, light) in [
            (16.0, 150.0),
            (20.0, 150.0),
            (20.0, 1000.0),
            (12.0, 5.0),
            (12.0, 10.0),
            (12.0, 20.0),
            (8.0, 10.0),
        ] {
            let found = ring_width(radius, seeing, light);
            assert!(
                found.is_none_or(|fwhm| fwhm > 1.5 * radius),
                "{radius}, {seeing}, {light}: {found:?}"
            );
        }
    }
}

/// A camera program can write the light of a pixel as a part of 1.
#[test]
fn stars_of_a_frame_from_0_to_1_have_a_flux() {
    let directory = TempDir::new().unwrap();
    let mut frame = Frame::new(640, 480).with_stars(&scattered(640, 480, 1e4), 4.0);
    for value in &mut frame.pixels {
        *value /= 65535.0;
    }
    frame.write(&directory.path().join("frame.fits"), -32);
    let answer = ask(&directory, "frame.fits").unwrap();
    assert!(answer.found > 0);
    assert!(answer.stars.iter().all(|star| star.flux > 0.0));
    assert!(answer.stars.windows(2).all(|two| two[0].flux > two[1].flux));
}

#[test]
fn saturated_stars_are_found_and_not_measured() {
    let directory = TempDir::new().unwrap();
    let mut stars = scattered(640, 480, 1e5);
    // These reach the largest 16-bit value over several pixels, which makes
    // them look wide.
    for star in stars.iter_mut().step_by(3) {
        star.flux = 5e6;
    }
    let frame = Frame::new(640, 480).with_stars(&stars, 4.0);
    frame.write(&directory.path().join("frame.fits"), 16);
    let answer = ask(&directory, "frame.fits").unwrap();
    assert_eq!(answer.found, stars.len());
    assert!(
        (width(&answer) - 4.0).abs() < 0.1,
        "{:?}",
        answer.median_fwhm
    );
}

#[test]
fn a_frame_with_no_stars_has_an_empty_answer() {
    let directory = TempDir::new().unwrap();
    Frame::new(640, 480).write(&directory.path().join("noise.fits"), 16);
    // A cap on the telescope, and a shutter that did not open.
    let flat = Frame {
        width: 640,
        height: 480,
        pixels: vec![100.0; 640 * 480],
    };
    flat.write(&directory.path().join("flat.fits"), 16);
    let blank = Frame {
        width: 640,
        height: 480,
        pixels: vec![f64::NAN; 640 * 480],
    };
    blank.write(&directory.path().join("blank.fits"), -32);
    for name in ["noise.fits", "flat.fits", "blank.fits"] {
        let answer = ask(&directory, name).unwrap();
        let empty = Answer {
            width: 640,
            height: 480,
            found: 0,
            stars: vec![],
            median_fwhm: None,
        };
        assert_eq!(answer, empty, "{name}");
    }
}

fn write(directory: &Path, name: &str, bytes: &[u8]) {
    std::fs::write(directory.join(name), bytes).unwrap();
}

/// The first plane of an image with one plane for each color. It is 8-bit,
/// with the scale and the sky of an ordinary frame in BSCALE and BZERO,
/// and a row in which 0 marks pixels with no value.
#[test]
fn the_first_plane_of_a_color_image_is_searched() {
    let directory = TempDir::new().unwrap();
    let stars = scattered(640, 480, 2e4);
    let frame = Frame::new(640, 480).with_stars(&stars, 4.0);
    let mut file = header(&[
        ("BITPIX", "8"),
        ("NAXIS", "3"),
        ("NAXIS1", "640"),
        ("NAXIS2", "480"),
        ("NAXIS3", "3"),
        ("BSCALE", "2.5D1"),
        ("BZERO", "900"),
        ("BLANK", "0"),
    ]);
    let stored = frame
        .pixels
        .iter()
        .map(|value| ((value - 900.0) / 25.0).clamp(1.0, 255.0) as u8);
    file.extend(stored);
    let row = file.len() - 640;
    file[row..].fill(0);
    file.resize(file.len() + 2 * 640 * 480, 255);
    write(directory.path(), "color.fits", &file);
    let answer = ask(&directory, "color.fits").unwrap();
    assert_eq!(
        (answer.width, answer.height, answer.found),
        (640, 480, stars.len())
    );
}

#[test]
fn a_file_that_is_no_frame_is_refused_with_the_reason() {
    let directory = TempDir::new().unwrap();
    let at = directory.path();
    let axes = |bitpix, naxis, width| {
        header(&[
            ("BITPIX", bitpix),
            ("NAXIS", naxis),
            ("NAXIS1", width),
            ("NAXIS2", "80"),
        ])
    };
    let axes_scaled = || {
        let one = [
            ("BITPIX", "8"),
            ("NAXIS", "2"),
            ("NAXIS1", "1"),
            ("NAXIS2", "1"),
        ];
        header(&[&one[..], &[("BSCALE", "'x'")]].concat())
    };
    let cases = [
        ("text", vec![b'x'; 2880], "the file is not FITS"),
        (
            "odd",
            axes("12", "2", "100"),
            "BITPIX is 12, which FITS does not define",
        ),
        (
            "table",
            axes("8", "0", "100"),
            "NAXIS is 0, so the first header does not describe an image",
        ),
        (
            "thin",
            axes("8", "2", "0"),
            "NAXIS1 is 0, and an image needs at least 1",
        ),
        (
            "word",
            axes("8", "2", "wide"),
            "NAXIS1 is \"wide\", which is not an integer",
        ),
        (
            "no-width",
            header(&[("BITPIX", "8"), ("NAXIS", "2")]),
            "the header has no NAXIS1",
        ),
        (
            "huge",
            axes("8", "2", "99999999999"),
            "NAXIS1 is 99999999999, and a side has at most 100000 pixels",
        ),
        (
            "large",
            header(&[
                ("BITPIX", "8"),
                ("NAXIS", "2"),
                ("NAXIS1", "90000"),
                ("NAXIS2", "90000"),
            ]),
            "90000 x 90000 pixels is more than 268435456",
        ),
        (
            "endless",
            [b"SIMPLE  =".to_vec(), vec![b' '; 201 * 2880]].concat(),
            "the header has no END in its first 200 blocks",
        ),
        (
            "scaled",
            [axes_scaled(), vec![0; 2880]].concat(),
            "BSCALE is \"'x'\", which is not a number",
        ),
    ];
    for (name, bytes, why) in cases {
        write(at, name, &bytes);
        let want = Failure::Refused(format!("frame: {name:?}: {why}"));
        assert_eq!(ask(&directory, name), Err(want));
    }
}

/// Another program may still write the file, so asking again can help.
#[test]
fn the_start_of_a_frame_is_not_a_wrong_question() {
    let directory = TempDir::new().unwrap();
    let header_of = |planes: &str| {
        header(&[
            ("BITPIX", "-64"),
            ("NAXIS", "3"),
            ("NAXIS1", "16384"),
            ("NAXIS2", "16384"),
            ("NAXIS3", planes),
        ])
    };
    let mut cut = Frame::new(100, 80).header(16);
    let no_end = [&cut[..160], &[b' '; 2720]].concat();
    cut.resize(cut.len() + 100 * 40 * 2, 0);
    let cases = [
        ("empty", vec![], "the file ends before its FITS header does"),
        (
            "no-end",
            no_end,
            "the file ends before its FITS header does",
        ),
        (
            "cut",
            cut,
            "the file is truncated: it has 10880 bytes, and its header describes 18880",
        ),
        (
            "endless",
            header_of("34359738368"),
            "the file is truncated: it has 2880 bytes, and its header describes 18446744073709551615",
        ),
    ];
    for (name, bytes, why) in cases {
        write(directory.path(), name, &bytes);
        let want = Failure::Unfinished(format!("frame: {name:?}: {why}"));
        assert_eq!(ask(&directory, name), Err(want));
    }
}

#[test]
fn a_path_out_of_the_directory_is_refused() {
    let outside = TempDir::new().unwrap();
    let secret = outside.path().join("secret.fits");
    Frame::new(100, 80).write(&secret, 16);
    let directory = TempDir::new().unwrap();
    let link = |to: &Path, name: &str| {
        std::os::unix::fs::symlink(to, directory.path().join(name)).unwrap();
    };
    link(&secret, "link.fits");
    link(outside.path(), "directory");
    let up = format!(
        "../{}/secret.fits",
        outside.path().file_name().unwrap().display()
    );
    for frame in [
        secret.to_str().unwrap(),
        &up,
        "link.fits",
        "directory/secret.fits",
    ] {
        let want = Failure::Refused(format!(
            "frame: {frame:?} leaves the directory of the frames"
        ));
        assert_eq!(ask(&directory, frame), Err(want));
    }
}

#[test]
fn a_path_inside_the_directory_can_have_links() {
    let directory = TempDir::new().unwrap();
    let night = directory.path().join("night");
    std::fs::create_dir(&night).unwrap();
    Frame::new(100, 80).write(&night.join("a.fits"), 16);
    std::os::unix::fs::symlink("night/a.fits", directory.path().join("latest.fits")).unwrap();
    assert!(ask(&directory, "latest.fits").is_ok());
    assert!(ask(&directory, "night/../night/a.fits").is_ok());
    let refused = |frame: &str| ask(&directory, frame).unwrap_err().to_string();
    assert_eq!(refused("b.fits"), "frame: \"b.fits\" does not exist");
    assert_eq!(refused("night"), "frame: \"night\" is not a file");
}

#[test]
fn a_missing_directory_is_the_fault_of_the_server() {
    let directory = TempDir::new().unwrap();
    let question = Question {
        frame: "a.fits".into(),
    };
    let failure = answer(&directory.path().join("gone"), &question).unwrap_err();
    assert!(
        matches!(&failure, Failure::Internal(why) if why.contains("/gone: ")),
        "{failure:?}"
    );
}
