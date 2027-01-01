//! `\`, which changes what the Sequencers do with their patterns in larger circles, such as a
//! fill every 8 bars. The programs of a room go together here as they do for the brackets, and
//! one that plays another form stays as it is, because a person chose that by hand.

use std::sync::Arc;

use recording::{Form, Sequencer, Tempo};
use serde_json::{Value, json};

use super::Performer;
use super::page::fields;
use super::sequencer::around;
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::pages::Pages;

/// The form with nothing in it. A program plays it when no other one fits.
const PLAIN: &str = "plain";

/// What a program does with its pattern, as `midi-operator` decides it from the same fields. The
/// status says so too, but a moment after a key.
pub trait Former {
    /// The form that plays, and nothing for a program without forms.
    fn form(&self, tempo: Tempo) -> &str;
    /// The form that plays while nobody chose one.
    fn usual_form(&self, tempo: Tempo) -> &str;
    fn has_form(&self, name: &str, tempo: Tempo) -> bool;
    /// The form that comes by steps after the one that plays among those that fit, by their
    /// numbers, if there is another one.
    fn another_form(&self, tempo: Tempo, by: isize) -> Option<&str>;
    /// Whether the chosen form is why the program isn't ready. It plays all the same, with
    /// another form.
    fn misses_its_form(&self, tempo: Tempo) -> bool;
}

fn fits(form: &Form, tempo: Tempo) -> bool {
    form.beats == 0 || form.beats == tempo.beats && form.unit == tempo.unit
}

fn named<'a>(sequencer: &'a Sequencer, name: &str) -> Option<&'a Form> {
    let mut forms = sequencer.status.forms.iter();
    forms.find(|form| form.name == name)
}

/// The forms that fit, by their numbers.
fn fitting(sequencer: &Sequencer, tempo: Tempo) -> Vec<&Form> {
    let forms = sequencer.status.forms.iter();
    let mut forms: Vec<_> = forms.filter(|form| fits(form, tempo)).collect();
    forms.sort_by_key(|form| form.number);
    forms
}

impl Former for Sequencer {
    fn form(&self, tempo: Tempo) -> &str {
        match named(self, &self.spec.form) {
            _ if self.status.forms.is_empty() => "",
            Some(chosen) if fits(chosen, tempo) => &chosen.name,
            Some(_) => PLAIN,
            None => self.usual_form(tempo),
        }
    }

    fn usual_form(&self, tempo: Tempo) -> &str {
        let chosen = self.chosen(tempo);
        let patterns = &self.status.patterns;
        let plays = patterns.iter().find(|pattern| pattern.name == chosen);
        let plays = plays.or_else(|| patterns.iter().min_by_key(|pattern| pattern.program));
        let of_style = |style: &String| {
            let mut forms = self.status.forms.iter();
            forms.find(|form| !style.is_empty() && form.default_for.contains(style))
        };
        plays
            .and_then(|plays| named(self, &plays.form).or_else(|| of_style(&plays.style)))
            .filter(|form| fits(form, tempo))
            .map_or(PLAIN, |form| &form.name)
    }

    fn has_form(&self, name: &str, tempo: Tempo) -> bool {
        named(self, name).is_some_and(|form| fits(form, tempo))
    }

    fn another_form(&self, tempo: Tempo, by: isize) -> Option<&str> {
        let forms = fitting(self, tempo);
        let plays = self.form(tempo);
        let next = match forms.iter().position(|form| form.name == plays) {
            _ if forms.is_empty() => return None,
            Some(_) if forms.len() == 1 => return None,
            Some(at) => around(at, by, forms.len()),
            None if by > 0 => around(0, by - 1, forms.len()),
            None => around(0, by, forms.len()),
        };
        Some(&forms[next].name)
    }

    fn misses_its_form(&self, tempo: Tempo) -> bool {
        match &*self.ready().reason {
            "FormNotFound" => true,
            "MeterNotPlayed" => {
                let chosen = named(self, &self.spec.form);
                chosen.is_some_and(|form| !fits(form, tempo))
                    && self.has(self.pattern(tempo), tempo)
            }
            _ => false,
        }
    }
}

impl Pages {
    /// The Sequencer whose forms the key goes through, if it has another one, and whether it
    /// changes alone. It's chosen as for the brackets ([`Self::pattern_target`]).
    pub(crate) fn form_target<'a>(&self, f: &'a Facts) -> (Option<&'a Arc<Sequencer>>, bool) {
        let all = &f.clock.sequencers;
        let changes = |each: &&Arc<Sequencer>| each.another_form(f.clock.tempo(), 1).is_some();
        if let Some(lit) = all.iter().find(|each| each.name() == self.sequencer) {
            return (Some(lit).filter(changes), true);
        }
        let others = || all.iter().filter(changes);
        let target = others()
            .find(|each| each.name() == self.clock.changed)
            .or_else(|| others().find(|each| each.is_on_drums()))
            .or_else(|| others().next());
        (target, false)
    }

    /// The form that the key goes to, and the Sequencers that play it then, the target first.
    fn forms_to<'a>(&self, f: &'a Facts, by: isize) -> (&'a str, Vec<&'a Arc<Sequencer>>) {
        let (Some(target), alone) = self.form_target(f) else {
            return ("", Vec::new());
        };
        let tempo = f.clock.tempo();
        let next = target.another_form(tempo, by).unwrap_or_default();
        let along = f.clock.sequencers.iter().filter(|each| {
            !alone
                && each.name() != target.name()
                && each.form(tempo) == target.form(tempo)
                && each.has_form(next, tempo)
        });
        (next, std::iter::once(target).chain(along).collect())
    }

    pub(crate) fn change_form(&mut self, f: &Facts, k: &KeyPress) {
        let (next, moves) = self.forms_to(f, if k.shift { -1 } else { 1 });
        if let Some(target) = moves.first() {
            target.name().clone_into(&mut self.clock.changed);
        }
        for each in moves {
            // Without a choice, the next pattern brings its own form again.
            let form = if each.usual_form(f.clock.tempo()) == next {
                Value::Null
            } else {
                json!(next)
            };
            self.write_sequencer(each, fields([("form", form)]));
        }
    }

    /// Says whose form the key changes.
    pub(crate) fn form_help(&self, f: &Facts) -> String {
        super::patterns::another("form", &self.forms_to(f, 1).1)
    }
}

#[cfg(test)]
mod tests;
