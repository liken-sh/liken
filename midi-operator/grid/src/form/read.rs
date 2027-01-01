use clock::log::quoted;

use super::{Change, Circle, Form, Line, Part, Pick, Play, Reach, Then};
use crate::label::is_word;
use crate::{Grid, TICKS_PER_QUARTER_NOTE, without_mark};

/// The bars of the longest circle that a form can have.
const LONGEST: i64 = 64;

/// What the lines have said so far. A circle names its parts before they're there.
#[derive(Default)]
struct Sheet {
    default_for: Vec<String>,
    default_lines: Vec<usize>,
    grid: Grid,
    strength: u8,
    ghosts: Option<u8>,
    circles: Vec<Circle>,
    parts: Vec<Part>,
    named: Vec<(usize, String)>, // the parts that the circles name, with their lines
}

impl Form {
    /// Reads the text of a form. An error names its line.
    pub fn read(text: &str) -> Result<Self, String> {
        let mut sheet = Sheet::default();
        for (index, line) in without_mark(text).split('\n').enumerate() {
            let line = line.split('#').next().unwrap_or_default().trim();
            if !line.is_empty() {
                sheet
                    .read(index + 1, line)
                    .map_err(|error| format!("line {}: {error}", index + 1))?;
            }
        }
        sheet.form()
    }
}

impl Sheet {
    fn read(&mut self, number: usize, line: &str) -> Result<(), String> {
        let word = first_word(line);
        let rest = line[word.len()..].trim();
        if word == "part" {
            return self.begin_part(number, rest);
        }
        let Some(part) = self.parts.last_mut() else {
            return self.set(number, word, rest);
        };
        if matches!(word, "default" | "meter" | "each" | "strength" | "ghosts") {
            return Err(format!("{word} has to come before the first part"));
        }
        let steps: String = rest.split_whitespace().collect();
        if steps.is_empty() {
            return Err(format!("{word} has no steps"));
        }
        part.lines.push(Line {
            number,
            name: word.to_owned(),
            steps,
        });
        Ok(())
    }

    fn set(&mut self, number: usize, word: &str, rest: &str) -> Result<(), String> {
        match word {
            "default" => return self.set_default(number, rest),
            "meter" => return self.grid.set(word, &[rest]),
            "each" => return self.add_circle(number, rest),
            "strength" => {
                let strength = rest.parse().ok().filter(|strength| *strength <= 20);
                self.strength = strength
                    .ok_or_else(|| format!("strength is {}, want 0 to 20", quoted(rest)))?;
            }
            "ghosts" => {
                let percent = rest.strip_suffix('%').unwrap_or(rest).trim().parse().ok();
                let percent = percent.filter(|percent| *percent <= 100);
                let wrong = || format!("ghosts is {}, want 0% to 100%", quoted(rest));
                self.ghosts = Some(percent.ok_or_else(wrong)?);
            }
            _ => {
                return Err(format!(
                    "there's no setting named {}, want default for, meter, each, strength, ghosts, or part",
                    quoted(word)
                ));
            }
        }
        Ok(())
    }

    fn set_default(&mut self, line: usize, rest: &str) -> Result<(), String> {
        let styles = rest.strip_prefix("for ").unwrap_or_default();
        if words(styles).next().is_none() {
            return Err(format!(
                "found {}, want one or more styles, such as: default for rock, soul",
                quoted(format!("default {rest}").trim())
            ));
        }
        for style in words(styles) {
            check_name("style", style)?;
            if self.default_for.iter().any(|other| other == style) {
                return Err(format!("the style {} is there twice", quoted(style)));
            }
            self.default_for.push(style.to_owned());
            self.default_lines.push(line);
        }
        Ok(())
    }

    fn add_circle(&mut self, line: usize, rest: &str) -> Result<(), String> {
        let (head, clauses) = rest.split_once(':').unwrap_or((rest, ""));
        let (["bars", ..], true) = (
            &head.split_whitespace().skip(1).collect::<Vec<_>>()[..],
            rest.contains(':'),
        ) else {
            return Err(format!(
                "found {}, want a circle such as: each 8 bars: play fill",
                quoted(&format!("each {head}"))
            ));
        };
        let bars = first_word(head);
        let bars = bars
            .parse()
            .ok()
            .filter(|bars: &i64| (2..=LONGEST).contains(bars) && bars.count_ones() == 1)
            .ok_or_else(|| {
                format!(
                    "the circle has {} bars, want 2, 4, 8, 16, 32, or 64",
                    quoted(bars)
                )
            })?;
        if let Some(other) = self.circles.iter().find(|other| other.bars == bars) {
            return Err(format!(
                "each {bars} bars is there already, in line {}. Write all of it in one line",
                other.line
            ));
        }
        if clauses.trim().is_empty() {
            return Err("the circle has nothing to do, want play, change, or then".into());
        }
        let mut circle = Circle {
            bars,
            play: None,
            changes: Vec::new(),
            reaches: Vec::new(),
            then: Then::default(),
            line,
            texts: Default::default(),
        };
        // A comma also separates the parts of a list, so what comes after one can belong
        // to the clause before it.
        let pieces: Vec<&str> = clauses.split(',').map(str::trim).collect();
        let begins = |piece: &str| matches!(first_word(piece), "play" | "change" | "then");
        if !begins(pieces[0]) {
            return Err(format!(
                "found {}, want play, change, or then",
                quoted(pieces[0])
            ));
        }
        let mut left = &pieces[..];
        while let [first, rest @ ..] = left {
            let end = rest.iter().position(|piece| begins(piece));
            let (more, next) = rest.split_at(end.unwrap_or(rest.len()));
            left = next;
            let word = first_word(first);
            let mut all = vec![first[word.len()..].trim()];
            all.extend(more);
            match word {
                "play" if circle.play.is_some() => return Err("play is there twice".into()),
                "play" => circle.play = Some(self.play(line, &all)?),
                "change" => {
                    for piece in &all {
                        let (change, reach) = self.change(line, piece)?;
                        circle.changes.push(change);
                        circle.reaches.push(reach);
                    }
                }
                _ => all.iter().try_for_each(|piece| circle.then.add(piece))?,
            }
            // What comes after a turn belongs to the part that plays, if there is one.
            let changes = word == "change" || word == "then" && circle.play.is_none();
            let text = &mut circle.texts[usize::from(changes)];
            if !text.is_empty() {
                text.push_str(", ");
            }
            text.push_str(&format!("{word} {}", all.join(", ")));
        }
        self.circles.push(circle);
        Ok(())
    }

    /// Reads what comes after the word play, such as "fill-a, fill-b in turn, 1st of 2".
    fn play(&mut self, line: usize, pieces: &[&str]) -> Result<Play, String> {
        if pieces == ["the pattern"] {
            return Ok(Play {
                choices: Vec::new(),
                pick: Pick::One,
                turn: (0, 1),
            });
        }
        let (mut names, mut in_turn, mut one_of) = (Vec::new(), false, false);
        let (mut from_either, mut turn) = (false, (0, 1));
        for (index, piece) in pieces.iter().enumerate() {
            let words: Vec<&str> = piece.split_whitespace().collect();
            match words[..] {
                [] => return Err("play has no part, want one such as: play fill".into()),
                ["from", "either"] => from_either = true,
                [nth, "of", turns] if nth != "one" => {
                    turn = read_turn(nth, turns).ok_or_else(|| {
                        format!("found {}, want a turn such as 1st of 2", quoted(piece))
                    })?;
                }
                _ => {
                    let mut name = *piece;
                    if let Some(rest) = name.strip_prefix("one of ").filter(|_| index == 0) {
                        (one_of, name) = (true, rest.trim());
                    }
                    if let Some(rest) = name.strip_suffix(" in turn") {
                        (in_turn, name) = (true, rest.trim());
                    }
                    let at_once = name.split(" and ").map(|name| self.name(line, name.trim()));
                    names.push((name, at_once.collect::<Result<Vec<usize>, String>>()?));
                }
            }
        }
        let count = names.len();
        let few = |what: &str| {
            let parts = if count == 1 { "1 part" } else { "no part" };
            Err(format!("play {what} has {parts}, want 2 or more"))
        };
        match (one_of, in_turn) {
            (true, true) => {
                return Err("play has both one of and in turn, want one of them".into());
            }
            (true, false) if count < 2 => return few("one of"),
            (false, true) if count < 2 => return few("in turn"),
            (false, false) if count == 0 => {
                return Err("play has no part, want one such as: play fill".into());
            }
            (false, false) if count > 1 => {
                let list: Vec<&str> = names.iter().map(|(name, _)| *name).collect();
                let list = list.join(", ");
                return Err(format!(
                    "play has {count} parts, want \"one of {list}\" or \"{list} in turn\""
                ));
            }
            _ => {}
        }
        if from_either && !in_turn {
            return Err("from either needs parts that play in turn".into());
        }
        Ok(Play {
            choices: names.into_iter().map(|(_, parts)| parts).collect(),
            pick: if in_turn {
                Pick::InTurn { from_either }
            } else {
                Pick::One
            },
            turn,
        })
    }

    /// Reads what comes after the word change, and the bars that it's for.
    fn change(&mut self, line: usize, piece: &str) -> Result<(Change, Reach), String> {
        let words: Vec<&str> = piece.split_whitespace().collect();
        let mut reach = Reach {
            bars: vec![1],
            of: 1,
        };
        let change = match words[..] {
            ["time", "to", drum] => Change::Time(drum.to_owned()),
            ["pattern", "to", name] => Change::Pattern(name.to_owned()),
            ["bar", bar, "of", of, "to", part] => {
                let wrong = || {
                    let found = quoted(&format!("bar {bar} of {of}"));
                    format!("found {found}, want one bar of 2 or 4, such as bar 2 of 4")
                };
                let of = of.parse().ok().filter(|of| [2, 4].contains(of));
                let of = of.ok_or_else(wrong)?;
                let bar = bar.parse().ok().filter(|bar| (1..=of).contains(bar));
                Change::Bar {
                    bar: bar.ok_or_else(wrong)?,
                    of,
                    part: self.name(line, part)?,
                }
            }
            ["add", part] => Change::Add(self.name(line, part)?),
            ["add", part, "in", "bars", ref bars @ .., "of", of] => {
                reach = Reach::read(bars, of)?;
                Change::Add(self.name(line, part)?)
            }
            ["ghosts", "to", "none"] => Change::NoGhosts,
            _ => {
                return Err(format!(
                    "found {}, want time to ride, pattern to a name, bar 2 of 4 to a part, add a part, or ghosts to none",
                    quoted(piece)
                ));
            }
        };
        Ok((change, reach))
    }

    /// Returns a number for the name of a part, which [`form`](Self::form) replaces.
    fn name(&mut self, line: usize, name: &str) -> Result<usize, String> {
        if name.is_empty() || name.contains(char::is_whitespace) {
            return Err(format!(
                "the part is {}, want the name of one",
                quoted(name)
            ));
        }
        self.named.push((line, name.to_owned()));
        Ok(self.named.len() - 1)
    }

    fn begin_part(&mut self, line: usize, rest: &str) -> Result<(), String> {
        let name = first_word(rest);
        if name.is_empty() {
            return Err("the part has no name, want one such as: part lift from beat 4".into());
        }
        check_name("part", name)?;
        if let Some(patterns) = rest[name.len()..].trim().strip_prefix("for ") {
            return self.begin_version(line, name, patterns);
        }
        if self.parts.iter().any(|part| part.name == name) {
            return Err(format!("the part {} is there already", quoted(name)));
        }
        let (reach, only) = match rest[name.len()..].split_once(" only") {
            Some((reach, only)) => (reach.trim(), words(only).map(str::to_owned).collect()),
            None => (rest[name.len()..].trim(), Vec::new()),
        };
        if only.is_empty() && reach.len() < rest[name.len()..].trim().len() {
            return Err("only has no name after it".into());
        }
        let from = match reach.split_whitespace().collect::<Vec<_>>()[..] {
            [] => 0,
            ["from", "beat", beat] => self.beat(beat)?,
            _ => {
                return Err(format!(
                    "found {}, want from beat 4, only snare, for a pattern, or nothing after the name",
                    quoted(reach)
                ));
            }
        };
        self.parts.push(Part {
            name: name.to_owned(),
            line,
            from,
            only,
            lines: Vec::new(),
            patterns: Vec::new(),
            versions: Vec::new(),
        });
        Ok(())
    }

    /// Begins a part that some patterns have in place of the one with the same name.
    fn begin_version(&mut self, line: usize, name: &str, patterns: &str) -> Result<(), String> {
        let patterns: Vec<String> = words(patterns).map(str::to_owned).collect();
        if patterns.is_empty() {
            return Err("for has no pattern after it".into());
        }
        for pattern in &patterns {
            check_name("pattern", pattern)?;
        }
        let quoted = quoted(name);
        let mut others = self.parts.iter().filter(|part| part.name == name);
        let first = others.next().ok_or_else(|| {
            format!("the part {quoted} is there for some patterns only, want a part {name} for the others before it")
        })?;
        let taken = |pattern: &&String| others.clone().any(|part| part.patterns.contains(pattern));
        if let Some(pattern) = patterns.iter().find(taken) {
            return Err(format!("the part {quoted} is there already for {pattern}"));
        }
        self.parts.push(Part {
            line,
            lines: Vec::new(),
            patterns,
            ..first.clone()
        });
        Ok(())
    }

    /// Returns where a beat is, in the grid's ticks.
    fn beat(&self, text: &str) -> Result<i64, String> {
        let beats = self.grid.beats;
        let is_number = text
            .bytes()
            .all(|byte| byte.is_ascii_digit() || byte == b'.');
        let beat = text
            .parse()
            .ok()
            .filter(|beat: &f64| is_number && (1.0..(beats + 1) as f64).contains(beat));
        let beat = beat.ok_or_else(|| {
            format!(
                "the beat is {}, want 1 to {beats}, or a place between two such as {beats}.5",
                quoted(text)
            )
        })?;
        let length = 4 * TICKS_PER_QUARTER_NOTE / self.grid.unit;
        Ok(((beat - 1.0) * length as f64).round() as i64)
    }

    /// Finds the parts that the circles name, and puts the circles in order.
    fn form(mut self) -> Result<Form, String> {
        let is_version = |part: &Part| !part.patterns.is_empty();
        let (versions, parts): (Vec<Part>, _) = self.parts.into_iter().partition(is_version);
        self.parts = parts;
        for version in versions {
            let mut parts = self.parts.iter_mut();
            if let Some(part) = parts.find(|part| part.name == version.name) {
                part.versions.push(version);
            }
        }
        let parts: Vec<&str> = self.parts.iter().map(|part| &part.name[..]).collect();
        let find = |(line, name): &(usize, String)| {
            let index = parts.iter().position(|part| part == name);
            index.ok_or_else(|| {
                let want = if parts.is_empty() {
                    format!("and the form has none. Begin one with: part {name}")
                } else {
                    format!("want {}", either(&parts))
                };
                format!(
                    "line {line}: there's no part named {}, {want}",
                    quoted(name)
                )
            })
        };
        let found: Vec<usize> = self.named.iter().map(find).collect::<Result<_, _>>()?;
        if let Some(part) = (0..parts.len()).find(|part| !found.contains(part)) {
            return Err(format!(
                "line {}: no circle plays the part {}. Name it in one, or take it out",
                self.parts[part].line, parts[part]
            ));
        }
        for circle in &mut self.circles {
            let plays = circle.play.iter_mut().flat_map(|play| &mut play.choices);
            plays.flatten().for_each(|part| *part = found[*part]);
            for change in &mut circle.changes {
                if let Change::Bar { part, .. } | Change::Add(part) = change {
                    *part = found[*part];
                }
            }
        }
        for circle in &self.circles {
            circle.check_parts(&self.parts)?;
        }
        self.circles.sort_by_key(|circle| circle.bars);
        // The next time takes a change back, so a change needs twice the bars of its circle.
        let needs = |circle: &Circle| circle.bars * if circle.changes.is_empty() { 1 } else { 2 };
        Ok(Form {
            default_for: self.default_for,
            default_lines: self.default_lines,
            meter: (!self.circles.is_empty()).then_some((self.grid.beats, self.grid.unit)),
            strength: self.strength,
            ghosts: self.ghosts.unwrap_or(100),
            parts: self.parts,
            longest: self.circles.iter().map(needs).max().unwrap_or(1),
            circles: self.circles,
        })
    }
}

impl Circle {
    /// Refuses parts that play at once when one of them would take the place of another.
    fn check_parts(&self, parts: &[Part]) -> Result<(), String> {
        for choice in self.play.iter().flat_map(|play| &play.choices) {
            for (index, &last) in choice.iter().enumerate() {
                let covered = choice[..index]
                    .iter()
                    .find(|&&first| parts[last].covers(&parts[first]));
                if let Some(&first) = covered {
                    return Err(format!(
                        "line {}: nobody would hear the part {}, because {} takes its place. Want parts for other beats or other drums",
                        self.line, parts[first].name, parts[last].name
                    ));
                }
            }
        }
        Ok(())
    }
}

impl Part {
    /// Whether it takes the place of everything that the other one can have.
    fn covers(&self, other: &Self) -> bool {
        let has_all =
            !other.only.is_empty() && other.only.iter().all(|name| self.only.contains(name));
        self.from <= other.from && (self.only.is_empty() || has_all)
    }
}

impl Reach {
    /// Reads the bars of "in bars 1 2 3 of 4".
    fn read(bars: &[&str], of: &str) -> Result<Self, String> {
        let read = || {
            let of = of.parse().ok().filter(|of| [2, 4].contains(of))?;
            let bar = |bar: &&str| bar.parse().ok().filter(|bar| (1..=of).contains(bar));
            let bars: Vec<i64> = bars.iter().map(bar).collect::<Option<_>>()?;
            (!bars.is_empty()).then_some(Self { bars, of })
        };
        read().ok_or_else(|| {
            let found = quoted(&[&["in", "bars"], bars, &["of", of]].concat().join(" "));
            format!("found {found}, want bars of 2 or 4, such as in bars 1 2 3 of 4")
        })
    }
}

impl Then {
    /// Reads "crash 8" or "hard".
    fn add(&mut self, piece: &str) -> Result<(), String> {
        match piece.split_whitespace().collect::<Vec<_>>()[..] {
            ["hard"] => self.hard = true,
            ["crash", digit] if matches!(digit.as_bytes(), [b'1'..=b'9']) => {
                self.crash = Some(digit.as_bytes()[0] - b'0');
            }
            _ => {
                return Err(format!(
                    "found {}, want crash 1 to crash 9, or hard",
                    quoted(piece)
                ));
            }
        }
        Ok(())
    }
}

/// Reads "1st" and "2" as the turn 0 of 2.
fn read_turn(nth: &str, turns: &str) -> Option<(usize, usize)> {
    let digits = nth.trim_end_matches(|each: char| !each.is_ascii_digit());
    let (turn, turns): (usize, usize) = (digits.parse().ok()?, turns.parse().ok()?);
    let is_ordinal = matches!(&nth[digits.len()..], "st" | "nd" | "rd" | "th");
    (is_ordinal && (1..=turns).contains(&turn) && (2..=8).contains(&turns))
        .then(|| (turn - 1, turns))
}

fn check_name(what: &str, name: &str) -> Result<(), String> {
    if is_word(name) {
        return Ok(());
    }
    Err(format!(
        "the {what} is {}, want lowercase letters, digits, and hyphens",
        quoted(name)
    ))
}

fn first_word(text: &str) -> &str {
    text.split_whitespace().next().unwrap_or_default()
}

/// The words of a list, with commas or without.
fn words(text: &str) -> impl Iterator<Item = &str> {
    text.split([',', ' ', '\t']).filter(|word| !word.is_empty())
}

/// Writes names as "a", "a or b", or "a, b, or c".
pub fn either(names: &[&str]) -> String {
    match names {
        [] => String::new(),
        [one] => (*one).to_owned(),
        [one, other] => format!("{one} or {other}"),
        [most @ .., last] => format!("{}, or {last}", most.join(", ")),
    }
}
