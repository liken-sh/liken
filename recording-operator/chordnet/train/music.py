# /// script
# requires-python = ">=3.12"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Makes songs from nothing, with the names of their chords.

The net in this directory learns only from these songs. There's no recording, no sample, and no
published list of chords in them: each sound is computed here, and the chords are drawn at random
from what music theory calls usual in a style. The songs aren't good. They only have to be so
varied that a real record is one more variation.

    uv run music.py 7 song.wav      writes song number 7 and prints its chords

A song is the same each time it's made, because its number seeds everything that's random in it.
"""

import sys
from dataclasses import dataclass

import numpy as np
from scipy.io import wavfile
from scipy.signal import butter, fftconvolve, lfilter

RATE = 22050
SECONDS = 60

# Songs for the training have the numbers from here on.
FIRST_SONG = 300_000

# One song in so many has passages without a chord: drums alone, applause, or nobody at all. A net
# that never heard those names a chord for a kick drum.
INTERRUPTED = 6

# The notes of each kind of chord, in semitones above its root.
SHAPES = {
    "": (0, 4, 7),
    "6": (0, 4, 7, 9),
    "7": (0, 4, 7, 10),
    "maj7": (0, 4, 7, 11),
    "maj9": (0, 4, 7, 11, 14),
    "add9": (0, 2, 4, 7),
    "69": (0, 4, 7, 9, 14),
    "9": (0, 2, 4, 7, 10),
    "13": (0, 4, 9, 10, 14),
    "7b9": (0, 4, 7, 10, 13),
    "7#9": (0, 4, 7, 10, 15),
    "sus2": (0, 2, 7),
    "sus4": (0, 5, 7),
    "m": (0, 3, 7),
    "m6": (0, 3, 7, 9),
    "m7": (0, 3, 7, 10),
    "m9": (0, 2, 3, 7, 10),
    "dim": (0, 3, 6),
    "m7b5": (0, 3, 6, 10),
}

# How often a song in a major key uses each chord: semitones above the keynote, minor or not, and
# a weight. Set by hand: the chords of the key first, then the ones that are often borrowed.
USUAL = [
    (0, False, 0.24),
    (7, False, 0.18),
    (5, False, 0.17),
    (9, True, 0.13),
    (2, True, 0.07),
    (4, True, 0.05),
    (10, False, 0.03),
    (2, False, 0.025),
    (4, False, 0.02),
    (9, False, 0.02),
    (5, True, 0.012),
    (3, False, 0.012),
    (8, False, 0.012),
    (7, True, 0.01),
    (0, True, 0.01),
]
RARE = 0.004

GUITAR_STRINGS = (40, 45, 50, 55, 59, 64)
STRUMMED = ("acoustic", "electric", "distorted", "guitar and organ", "picked")


@dataclass
class Chord:
    """A chord of a progression. The root is in semitones above the keynote."""

    root: int
    minor: bool
    kind: str | None  # None leaves the kind to the song
    bars: float


@dataclass
class Label:
    """What the net has to say from one second to another: a root from C = 0, and minor or not.
    There's no root where there's no chord."""

    start: float
    end: float
    root: int | None
    minor: bool


def without(labels, start, end):
    """The labels, with nothing between two seconds."""
    left = []
    for label in labels:
        if label.start < min(label.end, start):
            left.append(Label(label.start, min(label.end, start), label.root, label.minor))
        if label.end > max(label.start, end):
            left.append(Label(max(label.start, end), label.end, label.root, label.minor))
    return left


def frequency(note):
    """The frequency of a MIDI note, which may lie between two keys."""
    return 440 * 2 ** ((note - 69) / 12)


# ---------------------------------------------------------------------------------------------
# Progressions


def loop(rng, weights):
    """Two to eight chords that come again and again, as in most songs."""
    count = rng.choice([2, 3, 4, 4, 4, 6, 8])
    usual_bars = rng.choice([0.5, 1, 1, 1, 2])
    chords = []
    for _ in range(count):
        drawn = rng.choice(24, p=weights)
        while chords and drawn == chords[-1].root + 12 * chords[-1].minor:
            drawn = rng.choice(24, p=weights)
        bars = usual_bars if rng.random() < 0.8 else rng.choice([0.5, 1, 2])
        chords.append(Chord(int(drawn % 12), bool(drawn >= 12), None, bars))
    first, last = chords[0], chords[-1]
    if (first.root, first.minor) == (last.root, last.minor):
        chords.append(Chord((first.root + 7) % 12, False, None, usual_bars))
    return chords


def blues(rng, minor):
    """Twelve bars, or eight, of the first, fourth, and fifth chord with their sevenths."""
    form = [
        [0, 0, 0, 0, 5, 5, 0, 0, 7, 5, 0, 7],
        [0, 5, 0, 0, 5, 5, 0, 0, 7, 5, 0, 7],
        [0, 0, 5, 0, 7, 5, 0, 0],
    ][rng.choice(3, p=[0.6, 0.24, 0.16])]
    chords = []
    for root in form:
        if minor and root != 7:
            chords.append(Chord(root, True, "m7", 1))
        else:
            chords.append(Chord(root, False, str(rng.choice(["7", "7", "9", "13", ""])), 1))
    return chords


def jazz(rng):
    """Cadences of a second, a fifth, and a first chord, in keys that move."""

    def one_of(*kinds):
        return str(rng.choice(kinds))

    chords = []
    key = 0
    for _ in range(rng.integers(2, 5)):
        second, fifth, sixth = (key + 2) % 12, (key + 7) % 12, (key + 9) % 12
        bars = rng.choice([0.5, 1, 1])
        turn = rng.random()
        if turn < 0.45:
            chords += [
                Chord(second, True, one_of("m7", "m7", "m9"), bars),
                Chord(fifth, False, one_of("7", "9", "13", "7b9", "7#9"), bars),
                Chord(key, False, one_of("maj7", "69", "6", "maj9"), 2 * bars),
            ]
        elif turn < 0.65:
            chords += [
                Chord(second, True, "m7b5", bars),
                Chord(fifth, False, one_of("7b9", "7#9"), bars),
                Chord(key, True, one_of("m6", "m7", "m9"), 2 * bars),
            ]
        elif turn < 0.85:
            chords += [
                Chord(key, False, one_of("maj7", "69", "6"), 0.5),
                Chord(sixth, False, one_of("7", "9", "7b9"), 0.5),
                Chord(second, True, one_of("m7", "m9"), 0.5),
                Chord(fifth, False, one_of("7", "9", "13"), 0.5),
            ]
        else:
            chords.append(Chord(key, True, one_of("m7", "m9"), 2))
        key = (key + int(rng.choice([0, 0, 5, 8, 3, 10]))) % 12
    return chords


# ---------------------------------------------------------------------------------------------
# Sounds


def plucked(rng, note, samples, sustain, brightness, position):
    """A string: a triangle that runs through a loop and loses its high notes (Karplus-Strong)."""
    period = RATE / frequency(note)
    whole = int(period - 0.5)
    rest = period - 0.5 - whole
    allpass = (1 - rest) / (1 + rest)
    peak = max(1, int(whole * position))
    shape = np.concatenate([np.linspace(0, 1, peak, False), np.linspace(1, 0, whole - peak)])
    pick = np.diff(np.append(shape, 0)) * 3 + rng.normal(size=whole) * 0.05
    excited = np.zeros(samples)
    excited[: min(whole, samples)] = pick[: min(whole, samples)]
    excited = lfilter([brightness, 1 - brightness], 1, excited)
    feedback = np.zeros(whole + 3)
    feedback[0] = 1
    feedback[1] = allpass
    feedback[whole] -= sustain * 0.5 * allpass
    feedback[whole + 1] -= sustain * 0.5 * (1 + allpass)
    feedback[whole + 2] -= sustain * 0.5
    return lfilter([1.0, allpass], feedback, excited)


def sung(rng, note, samples, strengths, decay=0.0, stiffness=0.0, attack=0.004, vibrato=0.0):
    """A tone from overtones: strengths has one number for each. Pianos, organs, and voices."""
    time = np.arange(samples) / RATE
    bend = vibrato * np.sin(2 * np.pi * 5.5 * time) / 5.5
    sound = np.zeros(samples)
    for overtone, strength in enumerate(strengths, start=1):
        pitch = frequency(note) * overtone * np.sqrt(1 + stiffness * overtone**2)
        if pitch > 0.45 * RATE:
            break
        fade = np.exp(-time * decay * (1 + 0.3 * overtone))
        sound += strength * fade * np.sin(2 * np.pi * pitch * (time + bend) + rng.uniform(0, 6.28))
    return sound * np.minimum(1, time / attack)


def noise(rng, samples, fade):
    return rng.normal(size=samples) * np.exp(-np.arange(samples) / RATE / fade)


def loudness(sound):
    return np.sqrt(np.mean(sound**2)) + 1e-9


# ---------------------------------------------------------------------------------------------
# Passages without a chord


def thump(pitch, fade, glide):
    """A drum: a low tone that falls to its pitch at once and dies away."""
    time = np.arange(int(min(1.5, 6 * fade) * RATE)) / RATE
    return np.sin(2 * np.pi * pitch * time + glide * np.exp(-time / 0.02)) * np.exp(-time / fade)


def between(rng, low, high):
    """A random number, in which each octave is as likely as another."""
    return low * (high / low) ** rng.random()


def add_at(sound, start, tone):
    """Puts a tone into a sound, at a place in seconds."""
    first = int(start * RATE)
    last = min(first + len(tone), len(sound))
    if last > first:
        sound[first:last] += tone[: last - first]


def drums_alone(rng, samples):
    """An intro, a break, or a fill, on drums that are tuned any way."""
    sound = np.zeros(samples)
    step = 60 / rng.uniform(60, 180) / rng.choice([2, 4])
    kick = thump(between(rng, 35, 110), between(rng, 0.03, 0.35), rng.uniform(0, 12))
    toms = [
        thump(pitch, between(rng, 0.08, 0.4), rng.uniform(0, 6))
        for pitch in between(rng, 60, 110) * np.array([1, 1.3, 1.7])
    ]
    ring = thump(rng.uniform(150, 260), between(rng, 0.03, 0.15), 2) * rng.uniform(0, 0.8)
    snares = between(rng, 0.03, 0.15)
    busy = {"kick": rng.uniform(0.05, 0.4), "tom": rng.choice([0, 0, 0.1, 0.5]), "hat": rng.random()}
    backbeat = rng.random() < 0.7
    for count in range(int(samples / RATE / step)):
        place = count * step
        if count % 8 == 0 or rng.random() < busy["kick"]:
            add_at(sound, place, kick * rng.uniform(0.7, 1.2))
        if count % 8 == 4 and backbeat or rng.random() < 0.05:
            add_at(sound, place, 0.6 * noise(rng, int(6 * snares * RATE), snares))
            add_at(sound, place, 0.6 * ring)
        if rng.random() < busy["tom"]:
            add_at(sound, place, toms[rng.integers(3)] * rng.uniform(0.4, 1))
        if rng.random() < busy["hat"]:
            add_at(sound, place, 0.2 * noise(rng, int(0.2 * RATE), 0.02))
        if rng.random() < 0.02:
            add_at(sound, place, 0.4 * noise(rng, int(1.6 * RATE), 0.5))
    return sound


def hands_alone(rng, samples):
    """Congas, wood blocks, and shakers: they have a pitch, and still no chord."""
    sound = np.zeros(samples)
    step = 60 / rng.uniform(70, 170) / rng.choice([2, 4])
    skins = [
        thump(between(rng, 120, 1500), between(rng, 0.02, 0.2), rng.uniform(0, 2))
        for _ in range(rng.integers(1, 4))
    ]
    shaker = rng.uniform(0, 0.4)
    for count in range(int(samples / RATE / step)):
        if rng.random() < 0.6:
            add_at(sound, count * step, skins[rng.integers(len(skins))] * rng.uniform(0.3, 1))
        add_at(sound, count * step, shaker * noise(rng, int(0.1 * RATE), 0.02))
    return sound


def colored_noise(rng, samples):
    """Wind, waves, or a hum of machines: noise with any slope, which swells."""
    sound = rng.normal(size=samples)
    for _ in range(rng.integers(0, 3)):
        sound = lfilter(*butter(1, between(rng, 80, 5000), fs=RATE), sound)
    swell = np.sin(2 * np.pi * rng.uniform(0.05, 0.5) * np.arange(samples) / RATE)
    return sound / loudness(sound) * (1 + rng.uniform(0, 0.9) * swell)


def applause(rng, samples):
    """Many hands: very short noises, at any time."""
    claps = np.zeros(samples)
    places = rng.integers(0, samples, int(samples / RATE * between(rng, 15, 500)))
    np.add.at(claps, places, rng.uniform(0.2, 1, len(places)))
    return fftconvolve(claps, noise(rng, int(0.03 * RATE), between(rng, 0.002, 0.008)))[:samples]


def speech(rng, samples):
    """Something like a voice that talks: its pitch never stays, and its vowels change."""
    sound = np.zeros(samples)
    usual = between(rng, 85, 240)
    place = 0.0
    while place < samples / RATE:
        length = rng.uniform(0.08, 0.35)
        count = int(length * RATE)
        pitch = usual * 2 ** (np.linspace(rng.uniform(-5, 5), rng.uniform(-5, 5), count) / 12)
        turns = np.cumsum(pitch) / RATE
        mouth = (rng.uniform(250, 800), rng.uniform(900, 2400))
        vowel = np.zeros(count)
        for overtone in range(1, 25):
            strength = sum(np.exp(-(((overtone * pitch - peak) / 200) ** 2)) for peak in mouth)
            vowel += (strength + 0.05) * np.sin(2 * np.pi * overtone * turns)
        add_at(sound, place, vowel * np.hanning(count))
        if rng.random() < 0.5:
            add_at(sound, place, 0.5 * noise(rng, int(0.08 * RATE), 0.03))
        place += length + rng.choice([0, 0.02, 0.05, 0.5], p=[0.5, 0.2, 0.2, 0.1])
    return sound


def hiss(rng, samples):
    """Nobody plays."""
    return 0.003 * rng.normal(size=samples)


# Each passage, and how often it's chosen. Drums are what a record has most.
PASSAGES = (drums_alone, hands_alone, colored_noise, applause, speech, hiss)
CHOSEN = (0.55, 0.13, 0.08, 0.06, 0.1, 0.08)


ORGAN = (1, 0.7, 0.5, 0.4, 0.1, 0.3, 0.05, 0.3)
PIANO = tuple(1 / k**1.3 for k in range(1, 16))


# ---------------------------------------------------------------------------------------------
# A band


class Band:
    """The instruments of one song, and how they sound and play in all of it."""

    def __init__(self, number):
        rng = self.rng = np.random.default_rng(number)
        self.interrupted = number % INTERRUPTED == INTERRUPTED - 1
        self.samples = SECONDS * RATE
        self.beat = 60 / rng.uniform(66, 170)
        self.key = int(rng.integers(12))
        # How far the whole band is from 440 Hz, in semitones.
        self.detuned = rng.normal(0, 0.22)
        self.style = str(rng.choice(["song", "song", "song", "blues", "jazz"]))
        # How late the second half of a beat is, in beats.
        self.swing = 0.0
        if self.style == "jazz" or (self.style == "blues" and rng.random() < 0.7):
            self.swing = rng.uniform(0.12, 0.18)
        self.choose_harmony()
        self.choose_instruments()
        self.tracks = {name: np.zeros(self.samples) for name in ("chords", "bass", "voice", "drums")}

    def choose_harmony(self):
        rng = self.rng
        self.minor = rng.random() < (0.2 if self.style == "blues" else 0.45)
        weights = np.full(24, RARE)
        for root, minor, weight in USUAL:
            weights[root + 12 * minor] = weight
        if self.minor:
            weights[12:] *= 2.2
        self.weights = weights / weights.sum()
        self.richness = rng.random() * 0.6  # how often a chord has more than three notes
        self.inverted = rng.random() < 0.35
        self.pushed = rng.random() < 0.35  # chords may come half a beat before the bar

    def choose_instruments(self):
        rng = self.rng
        choices = {
            "song": [*STRUMMED, "organ", "piano", "synth", "synth"],
            "blues": ["electric", "distorted", "acoustic", "organ", "piano"],
            "jazz": ["piano", "piano", "electric", "synth"],
        }
        self.instrument = str(rng.choice(choices[self.style]))
        self.without_root = rng.random() < (0.6 if self.style == "jazz" else 0.12)
        self.strums = int(rng.choice([1, 2, 2, 4]))  # in a beat
        self.capo = int(rng.integers(0, 8))
        self.power_chords = rng.random() < 0.3
        self.doubled = rng.random() < 0.35  # the same guitar again, a little later
        self.drone = rng.random() < 0.12  # the keynote rings through each chord
        self.sustain = rng.uniform(0.99, 0.998)
        self.brightness = rng.uniform(0.3, 0.8)
        self.drive = rng.uniform(3, 20)
        # A synthesizer has any overtones at all.
        steepness = rng.uniform(0.3, 2.2)
        self.synth = [rng.uniform(0.2, 1) / k**steepness for k in range(1, 16)]
        self.synth_decay = float(rng.choice([0, 0.5, 1.5, 4]))
        self.riff = rng.random() < 0.25
        self.has_bass = rng.random() < 0.85
        self.walking = rng.random() < (0.9 if self.style == "jazz" else 0.2)
        self.has_drums = rng.random() < 0.75
        self.has_voice = rng.random() < 0.6
        self.second_voice = rng.random() < 0.35
        self.sliding = rng.random() < 0.5

    def progression(self):
        if self.style == "blues":
            return blues(self.rng, self.minor)
        if self.style == "jazz":
            return jazz(self.rng)
        return loop(self.rng, self.weights)

    def play(self):
        """Plays the song. Returns its sound and its labels."""
        rng = self.rng
        chords = self.progression()
        labels = []
        start = 0.0
        place = 0
        while start < SECONDS - 1:
            chord = chords[place % len(chords)]
            following = chords[(place + 1) % len(chords)]
            place += 1
            if place % len(chords) == 0 and rng.random() < 0.2:
                chords = self.progression()
            length = chord.bars * 4 * self.beat
            early = 0.5 * self.beat if self.pushed and start > 1 and rng.random() < 0.6 else 0.0
            root = (chord.root + self.key) % 12
            if labels:
                labels[-1].end = start - early
            labels.append(Label(start - early, start + length, root, chord.minor))
            self.play_chord(chord, root, start, early)
            if self.has_bass:
                self.play_bass(chord, root, (following.root + self.key) % 12, start)
            if self.has_voice:
                self.sing(chord, root, start)
            if self.riff:
                self.play_riff(chord, root, start)
            start += length
        if self.has_drums:
            self.play_drums()
        if self.interrupted:
            labels = self.interrupt(labels)
        return self.mix(), labels

    def interrupt(self, labels):
        """Stops the band for some passages, or for all of the song, and puts other sound there."""
        rng = self.rng
        alone = self.tracks["alone"] = np.zeros(self.samples)
        no_band = rng.random() < 0.4
        start = 0.0 if no_band or rng.random() < 0.5 else rng.uniform(4, 12)
        while start < SECONDS - 1:
            end = min(SECONDS, start + rng.uniform(3, 15))
            first, last = int(start * RATE), int(end * RATE)
            for name, track in self.tracks.items():
                if name != "alone":
                    fade = min(last - first, int(0.05 * RATE))
                    track[first : first + fade] *= np.linspace(1, 0, fade)
                    track[first + fade : last] = 0
            passage = PASSAGES[rng.choice(len(PASSAGES), p=CHOSEN)](rng, last - first)
            alone[first:last] = passage / max(1, np.abs(passage).max())
            # The room still has the last chord in it, so the first moments have no label.
            labels = [*without(labels, start, end), Label(start + 0.4, end, None, False)]
            start = end if no_band else end + rng.uniform(4, 14)
        return sorted(labels, key=lambda label: label.start)

    def add(self, track, sound, start, strength=1.0):
        """Puts a sound into a track, at a place in seconds."""
        first = max(0, int(start * RATE))
        last = min(first + len(sound), self.samples)
        if last > first:
            self.tracks[track][first:last] += strength * sound[: last - first]

    def swung(self, beats):
        """The place of a beat in seconds after the chord's start. The halves of beats swing."""
        return (beats + (self.swing if beats % 1 == 0.5 else 0)) * self.beat

    # The chords

    def kind_of(self, chord):
        if chord.kind is not None:
            return chord.kind
        rng = self.rng
        if chord.minor:
            if rng.random() < 0.03:
                return str(rng.choice(["dim", "m7b5"]))
            return str(rng.choice(["m7", "m7", "m9"])) if rng.random() < self.richness else "m"
        if rng.random() < 0.06:
            return str(rng.choice(["sus4", "sus2", "9"]))
        return str(rng.choice(["7", "maj7", "add9", "6"])) if rng.random() < self.richness else ""

    def notes_of(self, chord, root, keyboard=False):
        """The MIDI notes that a hand plays for a chord."""
        rng = self.rng
        members = [(root + step) % 12 for step in SHAPES[self.kind_of(chord)]]
        if keyboard or self.instrument not in STRUMMED:
            lowest = int(rng.integers(46, 58))
            notes = [lowest + (member - lowest) % 12 for member in members]
            if self.without_root:
                notes = [note for note in notes if note % 12 != root] or notes
            elif rng.random() < 0.5:
                notes.append(root + 36 + 12 * (root < 4))
            return notes
        notes = []
        for string in GUITAR_STRINGS:
            reach = [string + self.capo + fret for fret in range(4)]
            fitting = [note for note in reach if note % 12 in members]
            if not notes:
                # The lowest string that sounds has the root.
                fitting = [note for note in fitting if note % 12 == root]
            if fitting:
                notes.append(int(rng.choice(fitting)))
        if len(notes) > 3 and rng.random() < 0.25:
            notes = notes[-3:]
        if self.power_chords and self.instrument != "picked":
            notes = [note for note in notes if (note - root) % 12 in (0, 7)] or notes
        return notes

    def hits(self, chord):
        """The beats on which a chord is struck, counted from its start."""
        rng = self.rng
        beats = int(4 * chord.bars)
        if self.style == "jazz":
            first = 0.0 if rng.random() < 0.6 else 0.5
            later = [beat + rng.choice([0, 0.5]) for beat in range(1, beats) if rng.random() < 0.5]
            return [first, *later]
        if self.instrument == "organ":
            return [0.0]
        steady = np.arange(0, beats, 1 / self.strums)
        return [beat for beat in steady if beat % 1 == 0 or rng.random() < 0.65]

    def play_chord(self, chord, root, start, early):
        rng = self.rng
        notes = self.notes_of(chord, root)
        hits = self.hits(chord)
        if early:
            hits = [-0.5] + [beat for beat in hits if beat >= 0.5]
        for count, beat in enumerate(hits):
            if self.instrument == "organ":
                length = chord.bars * 4 * self.beat + early
            elif self.instrument == "picked":
                length = 1.6 * self.beat
            else:
                length = self.beat * (1 / self.strums + 0.15)
            struck = [notes[count % len(notes)]] if self.instrument == "picked" else notes
            if self.drone and self.instrument != "picked":
                struck = [*struck, self.key + 52]
            sound = self.struck(struck, int(length * RATE))
            place = start + self.swung(beat)
            self.add("chords", sound, place)
            if self.doubled:
                self.add("chords", sound, place + rng.uniform(0.005, 0.025), rng.uniform(0.3, 0.7))
        if self.instrument == "guitar and organ":
            samples = int(chord.bars * 4 * self.beat * RATE)
            for note in self.notes_of(chord, root, keyboard=True):
                self.add("chords", sung(rng, note + self.detuned, samples, ORGAN), start, 0.5)

    def struck(self, notes, samples):
        """The notes of one stroke: a guitar's strings follow one another."""
        rng = self.rng
        sound = np.zeros(samples)
        for count, note in enumerate(notes):
            late = min(samples - 1, int(0.008 * count * RATE)) if self.instrument != "organ" else 0
            left = samples - late
            pitch = note + self.detuned + rng.normal(0, 0.03)
            if self.instrument in STRUMMED:
                dull = 0.6 if self.instrument == "electric" else 1
                tone = plucked(rng, pitch, left, self.sustain, self.brightness * dull, rng.uniform(0.1, 0.3))
            elif self.instrument == "piano":
                tone = sung(rng, pitch, left, PIANO, decay=1.5, stiffness=3e-4)
            elif self.instrument == "synth":
                tone = sung(rng, pitch, left, self.synth, decay=self.synth_decay, attack=0.02)
            else:
                tone = sung(rng, pitch, left, ORGAN)
            sound[late:] += tone * rng.uniform(0.6, 1)
        if self.instrument == "distorted":
            sound = 0.7 * np.tanh(sound / (np.abs(sound).max() + 1e-9) * self.drive)
        return sound

    def play_riff(self, chord, root, start):
        """Single notes of a guitar: of the blues scale of the key, or of the chord's."""
        rng = self.rng
        for beat in np.arange(0, 4 * chord.bars, 0.5):
            if rng.random() > 0.6:
                continue
            if self.style != "song" or rng.random() < 0.5:
                note = self.key + 48 + rng.choice([0, 3, 5, 6, 7, 10, 12, 15, 17])
            else:
                note = root + 48 + rng.choice([0, 0, 3, 5, 7, 10, 12])
            tone = plucked(rng, note + self.detuned, int(0.6 * self.beat * RATE), 0.996, 0.6, 0.2)
            self.add("chords", tone, start + self.swung(beat), 0.8)

    # The others

    def play_bass(self, chord, root, next_root, start):
        rng = self.rng
        lowest = root
        if self.inverted and rng.random() < 0.3:
            lowest = (root + (3 if chord.minor else 4) if rng.random() < 0.5 else root + 7) % 12
        beats = int(4 * chord.bars)
        for beat in range(beats):
            if rng.random() < 0.15:
                continue
            note = lowest + 24 + 12 * (lowest < 4)
            if self.walking and self.style == "jazz" and beat == beats - 1:
                # The last step leads to the next root, from a semitone away.
                note = next_root + 24 + 12 * (next_root < 4) + rng.choice([-1, 1])
            elif beat and self.walking:
                note += rng.choice([0, 3 if chord.minor else 4, 7, 2, 5, 10, -2])
            elif beat:
                note += rng.choice([0, 0, 0, 0, 7, -5, 12])
            tone = plucked(rng, note + self.detuned, int(1.05 * self.beat * RATE), 0.997, 0.35, 0.2)
            self.add("bass", tone, start + beat * self.beat)

    def sing(self, chord, root, start):
        """A melody of the key or of the chord. Which overtones are strong changes like vowels."""
        rng = self.rng
        blue = self.style == "blues"
        scale = [0, 3, 5, 6, 7, 10, 12, 15] if blue else [0, 2, 4, 5, 7, 9, 11, 12]
        beat = 0.0
        while beat < 4 * chord.bars:
            length = rng.choice([0.5, 1, 1, 2])
            if rng.random() < 0.75:
                if rng.random() < (0.8 if blue else 0.5):
                    note = self.key + 60 + rng.choice(scale)
                else:
                    note = root + 60 + rng.choice([0, 3 if chord.minor else 4, 7])
                vowel = rng.integers(2, 8)
                strengths = [(2.5 if abs(k - vowel) < 2 else 1) / k for k in range(1, 16)]
                flat = rng.choice([0, 0, 0.5, 1]) if self.sliding else 0
                pitch = note + self.detuned + rng.normal(0, 0.15) - flat
                samples = int(0.95 * length * self.beat * RATE)
                place = start + self.swung(beat)
                tone = sung(rng, pitch, samples, strengths, 0.1, 0, 0.05, 0.006)
                self.add("voice", tone, place)
                if self.second_voice:
                    lower = pitch - rng.choice([3, 4, 5])
                    tone = sung(rng, lower, samples, strengths, 0.1, 0, 0.05, 0.006)
                    self.add("voice", tone, place, 0.6)
            beat += length

    def play_drums(self):
        rng = self.rng
        kick_time = np.arange(int(0.15 * RATE)) / RATE
        kick = np.sin(2 * np.pi * 55 * kick_time + 8 * np.exp(-kick_time / 0.02)) * np.exp(-kick_time / 0.05)
        short = int(0.15 * RATE)
        for beat in np.arange(0, SECONDS / self.beat, 0.5):
            place = self.swung(beat)
            if beat % 1 == 0.5 or rng.random() < 0.6:
                self.add("drums", noise(rng, short, 0.02), place, 0.35)
            if self.style == "jazz" and beat % 1 == 0:
                self.add("drums", noise(rng, 3 * short, 0.12), place, 0.25)
            if beat % 16 == 0 and rng.random() < 0.5:
                self.add("drums", noise(rng, int(1.6 * RATE), 0.5), place, 0.5)
            if beat % 2 == 0:
                self.add("drums", kick, place, 1.6)
            if beat % 2 == 1:
                self.add("drums", noise(rng, short, 0.05), place)

    # The studio

    def mix(self):
        rng = self.rng
        levels = {
            "chords": 1,
            "bass": rng.uniform(0.4, 2),
            "voice": rng.uniform(0.3, 1.8),
            "drums": rng.uniform(0.3, 1.1),
        }
        tracks = {
            name: levels.get(name, 1) * track / loudness(track)
            for name, track in self.tracks.items()
            if loudness(track) > 1e-6
        }
        sound = sum(tracks.values())
        hiss = 10 ** (-rng.uniform(15, 45) / 20)
        sound = sound + rng.normal(size=self.samples) * loudness(sound) * hiss
        if rng.random() < 0.8:
            sound = sound + self.room(tracks) * loudness(sound) * rng.uniform(0.1, 0.5)
        sound = self.equalized(sound)
        if rng.random() < 0.5:
            sound = np.tanh(sound / loudness(sound) * rng.uniform(0.2, 0.6))
        return (sound / np.abs(sound).max() * 0.8).astype(np.float32)

    def room(self, tracks):
        """What a room gives back of everything but the bass, with a loudness of 1."""
        rng = self.rng
        seconds = rng.uniform(0.25, 1.2)
        samples = int(1.5 * seconds * RATE)
        echo = rng.normal(size=samples) * np.exp(-6.9 * np.arange(samples) / RATE / seconds)
        echo = lfilter([0.5], [1, -0.5], echo)
        dry = sum(track for name, track in tracks.items() if name != "bass")
        wet = fftconvolve(dry, echo)[: self.samples]
        return wet / loudness(wet)

    def equalized(self, sound):
        """More or less of what's low, and less of what's high."""
        rng = self.rng
        low = lfilter(*butter(1, rng.uniform(150, 900), fs=RATE), sound)
        sound = sound + low * rng.uniform(-0.6, 1)
        dull = lfilter(*butter(1, rng.uniform(1500, 4000), fs=RATE), sound)
        return dull * rng.uniform(0.3, 1) + 0.4 * sound


def song(number):
    """Song number `number`: its sound, its labels, and how far it is from 440 Hz in semitones."""
    band = Band(FIRST_SONG + number)
    sound, labels = band.play()
    return sound, labels, band.detuned


def main():
    if len(sys.argv) != 3:
        sys.exit("want the number of a song and a file for its sound: music.py 7 song.wav")
    sound, labels, _ = song(int(sys.argv[1]))
    wavfile.write(sys.argv[2], RATE, sound)
    names = ("C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B")
    for label in labels:
        name = "-" if label.root is None else names[label.root]
        print(f"{label.start:6.2f} {label.end:6.2f} {name}{'m' if label.minor else ''}")


if __name__ == "__main__":
    main()
