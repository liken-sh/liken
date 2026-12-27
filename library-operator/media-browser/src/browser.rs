// The media browser: a stack of screens over a catalog source and an
// art store. The keyboard and the bus fold through one key handler.
// The home page is always the bottom of the stack, so the screen is never
// empty, and back at the home page moves focus to its first row. The
// browser never asks for the shade: the `media-screen` crate holds the
// shade, the focus gate, and the two windows, so a press that reaches
// this file is one to act on.

use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::{Space, Stack, canvas};
use iced_winit::core::{Color, Element, Length, Theme};

use media_screen::status::Activity;
use media_screen::{Bus, Moment};

use crate::art::{Art, ArtCounts};
use crate::audience::{self, Audience, Person};
use crate::bus::{self, next, play};
use crate::catalog::draw::Date;
use crate::catalog::search::Size;
use crate::catalog::{Identity, Selection, Source};
use crate::clock;
use crate::harness::{Screen, Waker};
use crate::log::Log;
use crate::look::{self, Ink};
use crate::motion::{Breath, Filling, Outline, Pace};
use crate::screens::person::biography::Biographies;
use crate::screens::upnext::{self, Next};
use crate::screens::{self, Step, home, lights, loading, volume};
use crate::views;

// This screen's copies of the stores beside the main ones, and the mark of
// a catalog that is still arriving.
mod copies;
// The ground under the page on top, and how the page rises when it lands.
mod grounding;
mod keys;
// The words the log lines use for screens, presses, and activities.
mod lines;
// The marks a person sets on a title, and where they are published.
mod marks;
mod position;
// The `Person` list as it changes under a running browser.
mod people;
// The focus outline: where it goes, how it travels, and how it breathes.
mod outline;
// One press and the line it prints.
mod press;
mod reader;
// The recommendations a person sends, and the picker that sends them.
mod recommend;
// The progress store's changes, read for the works a screen draws.
mod live;
// The refresh policy: the one place that decides when the browser reads
// a whole screen again.
mod refresh;
// The stack module: the screens a person descended through, and every
// move across them.
mod stack;

use grounding::Grounding;
use keys::key_of;
use marks::Marks;
use recommend::Recommending;
use refresh::Refresh;

/// The browsing screen, generic over where its rows and its art
/// come from, so one browser draws the catalog's file, a test fixture, and
/// the sample the same way.
pub struct Browser<S: Source, A: Art> {
    source: S,
    // The store is in a RefCell because a canvas program draws through
    // a shared reference while the store mutates its cache.
    store: RefCell<A>,
    // The home page is a field of its own, so the type guarantees a
    // screen to draw; the stack holds only descents.
    home: screens::Screen,
    stack: Vec<screens::Screen>,
    // Where the home page's reads run. Every read after the first goes
    // through here, so the frame thread draws while the read runs.
    reader: reader::Reader,
    // Where a person's biography is read, off the frame thread too.
    biographies: Biographies,
    // Whether the home page is behind the catalog. A change the source
    // reports marks it, whether or not a page covers the home page,
    // because back pops to the home page with no read of its own.
    home_stale: bool,
    // Whether the continue-watching row is behind the progress store. A
    // play that names everyone in the room marks it, and the row alone is
    // read again once the home page is on top.
    row_stale: bool,
    // The date the home page was read on. The day's draw is seeded by
    // the date, so a page read yesterday is behind today.
    home_date: Date,
    // Where the date comes from. It is a field so a test moves the day
    // without the wall clock.
    today: fn() -> Date,
    // The connection to the room's remotes, or nothing on a run that takes
    // the keyboard alone.
    bus: Option<Box<dyn Bus>>,
    // The topic this operator reads play requests on. The browser
    // publishes on the connection the crate already holds, so the topic
    // is held here and not in the crate, which reads none of it.
    play_topic: String,
    // The topic the browser keeps who is watching on, retained. It is
    // this browser's own message, written for the browser that starts
    // after this one, so the browser is both the writer and the reader.
    audience_topic: String,
    // One clock orders Play requests and marks from this screen.
    position_clock: position::Clock,
    marks: Marks,
    // The recommendations this screen sends, and the picker that sends them.
    recommending: Recommending,
    // Where the totals of the main copies arrive, and the mark that shows
    // how much of the catalog this screen has.
    totals_topics: bus::totals::Topics,
    filling: Filling,
    // The wall clock, in whole seconds since the Unix epoch. It is a
    // field so a test states the second every stamp carries. The run
    // clock cannot carry the stamp: it starts at zero on every run, and
    // the message must outlive the process.
    now: fn() -> i64,
    // The people in the room and the second of the last press. Every play
    // request is recorded against them, and every progress read is for
    // them.
    audience: Audience,
    // The watch that keeps the `Person` list current from its file, or
    // nothing on a run that named no file.
    people: Option<audience::watch::Watch>,
    // The refresh policy. It holds the shade and the cover, and the
    // browser decides neither: the crate brings the shade down and lifts
    // it, and the moment comes back here; the bus says in every status
    // whether a film covers the surface. It also holds every change that
    // waits for a whole screen's read, and it alone says when one runs.
    refresh: Refresh,
    // What the unit was doing in the last status. The browser holds it
    // because the return runs on the move to `Idle` and not on the word
    // `Idle` itself: the operator publishes a status on every change of
    // the unit, and the browser would otherwise return the page again
    // on each one.
    activity: Activity,
    // Whether the page's return waits for a frame. A film covers the
    // browser and the shade stops the loop, so the second a film ends
    // is not always a second a frame follows, and a return started
    // there would be spent before anyone saw a frame of it. The next
    // tick starts it, and every tick is a frame's.
    returning: bool,
    // The size a page's backdrop is decoded at, which is the size of the
    // window.
    page: (u32, u32),
    // The second of the last frame. The rest is measured from it.
    clock: f64,
    // The second at which the focused item's backdrop is asked for, or
    // nothing while focus moves or after the ask is spent.
    rest: Option<f64>,
    // The loading state the page under a chosen title is in, or nothing
    // while no title has been chosen.
    loading: Option<loading::Loading>,
    // How far down the lights are, or nothing while the room is at full.
    // The state runs beside the loading state, because the whole frame
    // dims and the curtain's logo does not.
    lights: Option<lights::Lights>,
    // The picker over the stack while the browser has no answer to who is
    // watching, and nothing once it has one.
    picker: Option<screens::audience::Picker>,
    // The faces of the known people, cut at every size a screen draws
    // them at, at the panel's scale. The browser cuts them again when the
    // `Person` list or the scale changes, and never in a frame.
    faces: audience::faces::Faces,
    // How many panel pixels one logical pixel spans, which the faces are
    // cut for.
    scale: f32,
    // The unit's name and parts from the last status. The picker draws
    // them as its identity block, and nothing else reads them.
    unit: screens::audience::identity::Unit,
    // The volume row's state, which the level moments the bus delivers fold
    // into.
    level: volume::Level,
    // The reading the strip draws, read at every tick.
    time: clock::Time,
    // Whether the strip over every screen holds focus. It is the
    // browser's field and not a screen's, because the strip is the
    // browser's layer, and it clears whenever the stack changes.
    on_strip: bool,
    // Which of the strip's targets holds focus while the strip holds it:
    // the glass, or the circles of the room.
    strip_focus: views::clock::strip::Target,
    // The second on the loop's own clock at which the minute turns, or
    // nothing before the first tick. The clock draws a reading to the
    // minute, so this is the one frame it asks for.
    minute: Option<f64>,
    // Where the lines for what a person does go. It is a field so a test
    // reads the lines the browser printed.
    log: Log,
    // What the press in flight did, which its line reports. The handlers
    // set it, and the press takes it when it ends.
    did: Option<String>,
    // The focus outline in motion and the focus it moves to, or nothing
    // while no layer answers where focus is.
    outline: Option<(Outline, outline::Target)>,
    // The second of the last press, which shortens every motion while a
    // key is held.
    pace: Pace,
    // When focus came to rest, which the outline's breath and the frames
    // of every motion run from.
    breath: Breath,
    // How many times the page on top changed. A move of focus travels only
    // inside one page, so the outline compares this count before and after
    // a press.
    pages: u64,
    // What the page on top, or the home page's banner, stands on.
    grounding: Grounding,
}

// How long focus stands still before the browser asks the store for the
// backdrop of the page under it. A press inside this window replaces the
// ask, so a walk across a wall decodes the backdrop of the item a person
// stopped on and no other.
const REST: f64 = 0.3;

// The size a run that asked for no window size decodes a backdrop at.
const PAGE: (u32, u32) = (1920, 1080);

impl<S: Source, A: Art> Browser<S, A> {
    /// Open the browser on its first screen, the home page.
    pub fn new(mut source: S, store: A) -> Self {
        let home_date = Date::today();
        // The first read is the one a person waits for, so the run says
        // how long it took, the way the reader thread says it of a re-read.
        let started = std::time::Instant::now();
        let home = screens::Screen::Home(home::Home::open(&mut source, &[], &[]));
        let ms = started.elapsed().as_secs_f64() * 1_000.0;
        eprintln!("media-browser: the home page opened in {ms:.1} ms");
        let reader = reader::Reader::new(source.reader());
        Self {
            source,
            store: RefCell::new(store),
            home,
            stack: Vec::new(),
            reader,
            biographies: Biographies::default(),
            home_stale: false,
            row_stale: false,
            home_date,
            today: Date::today,
            bus: None,
            play_topic: String::new(),
            audience_topic: String::new(),
            marks: Marks::default(),
            recommending: Recommending::default(),
            totals_topics: bus::totals::Topics::default(),
            filling: Filling::default(),
            position_clock: position::Clock::default(),
            now: clock::seconds,
            audience: Audience::default(),
            people: None,
            refresh: Refresh::default(),
            activity: Activity::Idle,
            returning: false,
            page: PAGE,
            clock: 0.0,
            rest: None,
            loading: None,
            lights: None,
            picker: None,
            faces: audience::faces::Faces::default(),
            scale: 1.0,
            unit: screens::audience::identity::Unit::default(),
            level: volume::Level::default(),
            time: clock::now(),
            on_strip: false,
            strip_focus: views::clock::strip::Target::default(),
            minute: None,
            log: Log::default(),
            did: None,
            outline: None,
            pace: Pace::default(),
            breath: Breath::default(),
            pages: 0,
            grounding: Grounding::default(),
        }
    }

    /// The browser on a window of this size. A page's backdrop is decoded
    /// at this size, so the decode the wall asked for is the one the page
    /// draws.
    pub fn with_page(mut self, page: (u32, u32)) -> Self {
        self.page = page;
        self
    }

    /// The browser that prints the milliseconds each home read takes,
    /// which the measured run asks for.
    pub fn with_timing(self, timed: bool) -> Self {
        self.reader.timed(timed);
        self
    }

    /// The browser on a bus, the topic it publishes a play request on,
    /// and the topic it keeps who is watching on. A `Player` whose status
    /// names no bus wires none, and the browser then takes the keyboard
    /// alone.
    pub fn with_bus(
        mut self,
        bus: Option<Box<dyn Bus>>,
        play_topic: String,
        audience_topic: String,
    ) -> Self {
        self.bus = bus;
        self.play_topic = play_topic;
        self.audience_topic = audience_topic;
        self
    }

    /// The browser that publishes each mark a person sets under this
    /// branch of the tree, the one the namespace's plays are under, as the
    /// mark of this `Player`'s screen. A run with no branch publishes none.
    pub fn with_marks(mut self, branch: String, player: String) -> Self {
        self.marks = Marks::new(branch, player);
        self
    }

    /// The browser that publishes each recommendation a person sends under this
    /// branch of the tree, as the press of this `Player`'s screen. A run with
    /// no branch publishes none.
    pub fn with_recommendations(mut self, branch: String, player: String) -> Self {
        self.recommending = Recommending::new(branch, player);
        self
    }

    /// The browser over this `Person` list, with the audience the run named
    /// already answered. An empty list is a cluster with no `Person`, and
    /// the browser then asks nobody and records nobody.
    pub fn with_audience(mut self, people: Vec<Person>, preset: Vec<String>) -> Self {
        self.audience = Audience::new(people);
        if !preset.is_empty() {
            self.audience.answer(preset, 0.0);
        }
        // The home page opened before the audience was known, so its
        // continue-watching row is behind, and the loop's first pass reads
        // the page again.
        self.home_stale = true;
        self.recut();
        self
    }

    /// Keep the `Person` list current from this file while the browser
    /// runs. A change reaches every place the browser draws people on the
    /// next pass of the loop.
    pub fn with_people_file(mut self, path: Option<std::path::PathBuf>) -> Self {
        self.people = path.map(audience::watch::Watch::start);
        self
    }

    /// The people in the room, which the picker draws and a play request is
    /// recorded against.
    pub fn audience(&self) -> &Audience {
        &self.audience
    }

    /// Whether the shade is down. The frame is black while it is.
    pub fn asleep(&self) -> bool {
        self.refresh.asleep()
    }

    // The picker goes up as a layer over the stack and pops nothing, so
    // the screen under it is the one that comes back when the answer is
    // taken. The people of the current answer start chosen. An audience
    // that needs an answer holds none, so a picker raised by the ask
    // starts with nobody.
    fn raise_picker(&mut self) {
        let chosen = self.audience.chosen(self.clock);
        // The other picker asked on behalf of the room that this one asks
        // about, so it goes.
        self.recommending.picker = None;
        self.picker = Some(screens::audience::Picker::open(
            self.audience.known().len(),
            &chosen,
        ));
        self.did("raised the person picker");
    }

    // The picker as a layer over the stack, while the picker is up.
    fn picker_layer(&self) -> Option<screens::audience::Layer<'_>> {
        self.picker.as_ref().map(|picker| screens::audience::Layer {
            people: self.audience.known(),
            faces: &self.faces,
            picker,
            unit: &self.unit,
        })
    }

    // Raise the picker where the browser has no answer to who is watching.
    // The answer is whether it went up, which is a frame to draw. A
    // browser that knows no people never asks. Neither does one under the
    // shade or under a standing loading state, because nobody sees a picker
    // drawn there. A loading state that has begun to leave asks, because a
    // press there reaches the page (press.rs), and the ask must come first.
    fn ask(&mut self) -> bool {
        // The idle window ends an answer whether or not anybody pressed, so
        // the message on the bus goes here as well as on a press.
        if self.audience.lapse(self.clock) {
            self.lapsed();
        }
        let due = self.picker.is_none()
            && !self.asleep()
            && !self.curtain_stands()
            && self.audience.needs_answer(self.clock);
        if due {
            self.raise_picker();
        }
        due
    }

    // Whether a loading state stands over the page and has not begun to
    // leave. The press gate and the ask read the same test, so a press that
    // reaches the page never skips the ask.
    fn curtain_stands(&self) -> bool {
        self.loading.as_ref().is_some_and(|state| !state.leaving())
    }

    // Take the picker's answer: set who is watching, drop the gate, put
    // the room on the bus, and read again for the new people.
    fn answered(&mut self, chosen: Vec<usize>) {
        let names = self.names(&chosen);
        let people = lines::people(&names);
        self.audience.answer(names, self.clock);
        self.picker = None;
        let sent = match self.publish_audience((self.now)()) {
            true => format!("sent it on {}", self.audience_topic),
            false => {
                "sent nothing, because this browser has no audience topic on a bus".to_string()
            }
        };
        self.did(format!(
            "answered who is watching with {people}, and {sent}"
        ));
        self.read_again();
    }

    // Read again for the people who are watching now. The home page goes
    // through its own reader, and the screen on top reads its progress
    // here, because both were read for whoever was watching before.
    fn read_again(&mut self) {
        self.home_stale = true;
        self.read_people();
    }

    // Put the answer on the bus, retained, under this wall second. The
    // browser that starts after this one reads it back, so a pod that
    // restarts inside the idle window draws the room it had and asks
    // nobody. A
    // run with no bus, and one the operator named no topic for, keeps the
    // answer to itself and behaves the same in every other way.
    //
    // An audience with no answer publishes nothing: the message that
    // clears the topic is the lapse's, and it says something else.
    //
    // The answer is whether the message went out.
    fn publish_audience(&mut self, at: i64) -> bool {
        let Some(people) = self.audience.watching(self.clock) else {
            return false;
        };
        let Some(bus) = &self.bus else {
            return false;
        };
        if self.audience_topic.is_empty() {
            return false;
        }
        bus.publish(
            &self.audience_topic,
            bus::audience::payload(&people, at),
            true,
        );
        self.audience.stamped(at);
        true
    }

    // The answer lapsed, so the message goes with it. An empty payload is
    // how MQTT drops a retained message, and without the clear a browser
    // that starts next would read a room that went home hours ago.
    fn clear_audience(&self) {
        let Some(bus) = &self.bus else {
            return;
        };
        if self.audience_topic.is_empty() {
            return;
        }
        bus.publish(&self.audience_topic, Vec::new(), true);
    }

    // The idle window ended the answer to who is watching. The line
    // prints once per answer, because the audience answers a lapse once.
    fn lapsed(&mut self) {
        self.clear_audience();
        let cleared = match self.bus.is_some() && !self.audience_topic.is_empty() {
            true => format!("cleared the message on {}", self.audience_topic),
            false => {
                "cleared nothing, because this browser has no audience topic on a bus".to_string()
            }
        };
        self.log.line(format!(
            "the answer to who is watching lapsed, and {cleared}"
        ));
    }

    // The bus session started, so this client republishes the retained
    // state it owns, which is the rule every program on this broker
    // follows. A reconnect is not a press, so the answer keeps the stamp
    // it carries and ages the way it would have. An answer that never
    // reached the bus, which is the one a run named on the command line,
    // goes out under the second of the connection.
    fn republish_audience(&mut self) {
        let at = match self.audience.stamp() {
            0 => (self.now)(),
            stamp => stamp,
        };
        self.publish_audience(at);
    }

    // Take the room off the bus: the message this browser wrote before it
    // restarted, which the broker kept and delivered on the subscription.
    // The browser takes it only where it holds no answer of its own, so a
    // run that named an audience, and one that has already asked, both
    // keep the newer answer.
    //
    // A stamp further back than the idle window is a room that went home,
    // and the browser then asks as it would have with no message at all.
    fn restore(&mut self, payload: &[u8]) {
        if self.audience.watching(self.clock).is_some() {
            return;
        }
        let Some(held) = bus::audience::held(payload) else {
            return;
        };
        let age = ((self.now)() - held.at) as f64;
        if age > audience::IDLE_SECONDS {
            return;
        }
        // The run clock starts at zero, so the stamp comes back onto it as
        // the distance from now, which is a second before zero on a run
        // that has just opened. The lapse measures that distance the same
        // way either side of zero.
        let names: Vec<String> = held.people.into_iter().map(|person| person.name).collect();
        self.log.line(format!(
            "took who is watching from the retained message on {}: {}",
            self.audience_topic,
            lines::people(&names)
        ));
        self.audience.answer(names, self.clock - age);
        self.audience.stamped(held.at);
        // A picker the ask raised stands over the screen with nobody part
        // way through an answer, so the room that came back closes it. One
        // somebody is answering stands: their answer is the newer one.
        if self
            .picker
            .as_ref()
            .is_some_and(screens::audience::Picker::untouched)
        {
            self.picker = None;
        }
        self.read_again();
    }

    // One press against the audience. It holds a standing answer open, and
    // it moves the stamp on the bus at most once a minute, so a walk
    // across a wall publishes one message and not one per key. A press
    // that finds a lapsed answer clears the message instead: the room went
    // home, and the browser asks who is here now.
    fn pressed(&mut self) {
        if self.audience.touch(self.clock) {
            self.lapsed();
            return;
        }
        let now = (self.now)();
        if self.audience.stamp_due(now) {
            self.publish_audience(now);
        }
    }

    // Fold one moment in. A press is a key by another route, and the
    // crate already applied the focus gate and the play gate, so a
    // press that arrives here is one to act on. A press the browser
    // binds no key for changes nothing.
    fn receive(&mut self, moment: Moment) {
        match moment {
            Moment::Press(name) => match key_of(&name) {
                Some(key) => {
                    self.press(key, Some(&name));
                }
                None => self.log.line(format!(
                    "press {name}: changed nothing, because no key is bound to it"
                )),
            },
            Moment::Sleep => {
                self.log.line("the shade is down");
                self.refresh.shade(true);
            }
            // A press that lifted the shade over a lit panel is the next
            // moment of the same fold, so it acts on the page this wake
            // uncovers. The wake starts the exit of a loading state the
            // shade came down over, and a state that leaves holds no press
            // (press.rs).
            Moment::Wake => {
                self.log.line("the shade is up");
                self.refresh.shade(false);
                self.refresh.cover(false);
                self.presented();
                self.lifted();
            }
            Moment::Clock(clock) => {
                if let Err(error) = self.position_clock.observe(&clock) {
                    self.log.line(format!("ignoring the player clock: {error}"));
                }
            }
            // The status is the whole word the browser has on whether a
            // film is over its surface. Starting leaves the page and its
            // pulse on the screen; the film covers it once it plays. The
            // move to `Idle` is the end of the work the page asked for,
            // whether the film played through or the `Play` never
            // played, so the page comes back where it was with its
            // return and a read of what changed under the film. The
            // compositor shows this window again the moment the film's
            // surface goes, so the return needs no window of its own.
            //
            // The move away from `Idle` is the one way the lights go
            // down, because a film is on its way to this screen whether
            // or not this browser asked for it: a `Play` that kubectl,
            // another client, or an automation created dims the page the
            // same way and lifts it at the end. The curtain is the
            // select's and the lights are the status's, and the two
            // states run beside each other, so a select whose `Play` is
            // still on its way draws its curtain over a page at full
            // brightness.
            Moment::Status(status) => {
                // The operator publishes a status on every change of the
                // unit, so only a change of activity is a line.
                if self.activity != status.activity {
                    self.log.line(format!(
                        "the player went from {} to {}",
                        lines::activity(self.activity),
                        lines::activity(status.activity)
                    ));
                }
                if self.activity != Activity::Idle && status.activity == Activity::Idle {
                    self.returning = true;
                    if self.activity == Activity::Playing {
                        self.film_ended();
                    }
                    self.lifted();
                }
                if self.activity == Activity::Idle && status.activity != Activity::Idle {
                    self.lights = Some(lights::Lights::entered(self.clock));
                }
                // A film that plays has started the work the curtain's line
                // named, so the line clears, and an offer taken at the
                // credits names the next work on its own request.
                if status.activity == Activity::Playing
                    && let Some(state) = &mut self.loading
                {
                    state.played();
                }
                self.activity = status.activity;
                self.source.yield_to_film(status.activity != Activity::Idle);
                self.refresh.cover(status.activity == Activity::Playing);
                self.unit = screens::audience::identity::Unit::of(&status);
            }
            // A level brings up the volume row, which draws over every
            // screen.
            Moment::Level { volume, pressed } => self.level.fold(volume, pressed, self.clock),
            // The picker's identity block reads focus from the status and
            // draws no beat when focus moves, so a focus moment changes
            // nothing here.
            Moment::Focus { .. } => {}
            // A person took the offer the display drew. The bytes are the
            // request this browser wrote onto that Play.
            Moment::PlayNext(request) => self.play_next(&request),
            // The room, as the broker kept it for this screen. A retained
            // delivery is the catch-up on the subscription, which is the
            // message the browser before this one left. A live delivery is
            // the echo of this browser's own publish, and it says nothing
            // this browser does not already hold.
            Moment::Message {
                topic,
                payload,
                retained,
            } => {
                if retained && topic == self.audience_topic {
                    self.restore(&payload);
                }
                self.totals_arrived(&topic, &payload);
            }
            Moment::Connected => {
                self.republish_audience();
                self.republish_recommendations();
            }
        }
    }

    // Start what follows the film that is playing. The block is this
    // browser's own words, so it reads the resume position and the next
    // offer the way the page that wrote the first request read them, and
    // the run chains. A block this browser did not write starts nothing.
    fn play_next(&mut self, payload: &[u8]) {
        let Some(request) = next::request(payload) else {
            self.log.line(
                "the player asked for up next, and the ask carried no request of this browser's",
            );
            return;
        };
        self.log.line(format!(
            "the player asked for up next: {} in {}",
            request.selection.named(),
            request.library
        ));
        let people = self.audience.current(self.clock).to_vec();
        let (start, next) = upnext::again(&mut self.source, &request, &people);
        self.take(Step::Play {
            library: request.library,
            selection: request.selection,
            start,
            next: next.map(Box::new),
            recorded: true,
        });
    }

    // Fold everything the bus delivered since the last wake. The answer is
    // whether anything folded.
    fn drain_bus(&mut self) -> bool {
        let moments = match &self.bus {
            Some(bus) => bus.drain(),
            None => return false,
        };
        let folded = !moments.is_empty();
        for moment in moments {
            self.receive(moment);
        }
        folded
    }

    // Ask the reader for the home page, but only where the page is
    // behind: a change the source reported, or a day other than the one
    // it was read on. A read in place lands on this call, and a read on
    // the thread lands on a later pass.
    // The answer is whether a page landed, which is a frame to draw.
    fn refresh_home(&mut self) -> bool {
        let today = (self.today)();
        if !self.home_stale && self.home_date == today {
            return false;
        }
        let room = self.audience.room(self.clock);
        let viewers = self.audience.viewers(self.clock);
        self.reader.ask(&mut self.source, today, room, viewers);
        self.landed_home()
    }

    // Take what the reader answered, where anything landed: a whole page, or
    // the rows about the people at the screen alone. The answer is whether
    // the home page changed, which is a frame to draw.
    fn landed_home(&mut self) -> bool {
        let landed = self.reader.take();
        let changed = !landed.is_empty();
        for read in landed {
            let read = match read {
                reader::Landed::Plays(plays) => {
                    self.landed_plays(plays);
                    continue;
                }
                read => read,
            };
            let screens::Screen::Home(home) = &mut self.home else {
                continue;
            };
            match read {
                reader::Landed::Page(page) => {
                    self.home_date = page.date;
                    self.home_stale = false;
                    home.apply(page);
                }
                reader::Landed::Rows(rows) => home.apply_rows(rows),
                reader::Landed::Plays(_) => {}
            }
        }
        changed
    }

    // Whether the screen under a picker goes all the way to black. A
    // picker's own shade lets a trace of the screen through, and a trace of a
    // light page is a mid gray with its words still on it.
    fn hidden(&self) -> bool {
        let asking = self.picker_layer().is_some() || self.recommend_layer().is_some();
        asking && self.top().titled() && self.grounding.footing().pale()
    }

    // The browser is on the screen again, whether the film played
    // through or the `Play` never started, so the page comes back and the
    // lights come up with it.
    fn presented(&mut self) {
        // A curtain dims the room with no word from the `Player`, so a page
        // a `Play` never covered comes back up at the same pace.
        // Only a title's page fills the frame with its color. The home page is
        // black whatever card its banner shows.
        let pale = self.top().titled() && self.grounding.footing().pale();
        let up = match pale {
            true => look::LIGHTS_UP_PALE,
            false => look::LIGHTS_UP,
        };
        if self.curtain_stands() && self.lights.is_none() && pale {
            self.lights = Some(lights::Lights::lifting(self.room(), self.clock, up));
        }
        if let Some(state) = &mut self.loading {
            state.leave(self.clock);
        }
        if let Some(lights) = &mut self.lights {
            lights.lift(self.clock, up);
        }
    }

    // How bright the room is now. The lights answer the `Player`, and the
    // curtain dims the room on its own as the page leaves, so the room is at
    // its floor by the second the light logo and name are at the centre, on a
    // pale page too.
    fn room(&self) -> f32 {
        let lights = self.lights.map_or(1.0, |state| state.level(self.clock));
        let away = self
            .loading
            .as_ref()
            .map_or(0.0, |state| state.curtain(self.clock).away);
        lights.min(1.0 - away * (1.0 - look::LIGHTS_FLOOR))
    }

    // The shade lifted, so the home page is read again where it is
    // behind: a change the source reported while the shade was down, or a
    // shade that lifts on a new day, whose draw is another day's. The home
    // page is read whether or not a screen covers it, because back pops to
    // it with no draw of its own.
    fn lifted(&mut self) {
        self.refresh_home();
    }

    // Resolve the choice through the catalog and publish it. The browser
    // resolves the list because it holds the catalog, and the operator
    // creates the `Play` because it holds the credential. A choice with
    // no main file starts nothing, and the line in the pod log is the
    // only sign of the gap.
    //
    // The answer is whether the catalog resolved a film, and not whether
    // the request went out. A run with no bus browses the same way, and
    // the page it draws while it waits is the same page.
    fn request_play(
        &mut self,
        library: &str,
        selection: &Selection,
        start: Option<i64>,
        next: Option<&Next>,
        recorded: bool,
    ) -> bool {
        let people = self.audience.current(self.clock).to_vec();
        self.did(format!("asked to play {}", selection.named()));
        let items = self.source.play(library, selection);
        // Every step carries its start in the chosen work's own seconds, and
        // the request names a second of the file, so the start of the work
        // in its file is added here, in one place. A later episode of a file
        // of several starts at its own share of the file.
        let begins = items.first().and_then(|item| item.start);
        let start = match begins {
            Some(0) | None => start,
            Some(begins) => Some(start.unwrap_or(0) + begins),
        };
        let asked = format!(
            "play {} in {library} {} for {}",
            selection.named(),
            lines::start(start),
            lines::people(&people)
        );
        if !items.is_empty() && begins.is_none() {
            self.log.line(format!(
                "{asked}: starts at the beginning of the file, because the file holds \
                 several episodes and has no duration to split"
            ));
        }
        if items.is_empty() {
            self.log.line(format!(
                "{asked}: sent nothing, because the catalog holds no file to play"
            ));
            return false;
        }
        // The work is read before the bus is borrowed, because the read
        // wants the source and the publish holds a borrow of the bus.
        // A play that is not to be recorded names no work, as a trailer
        // names none, and the progress store then keeps it against the
        // `Player` alone.
        let identity = match recorded {
            true => self.source.identity(library, selection),
            false => Identity::default(),
        };
        let next = next.map(|next| upnext::resumed(&mut self.source, next, &people));
        let files = lines::count(items.len(), "file");
        let Some(bus) = &self.bus else {
            self.log.line(format!(
                "{asked}: sent nothing, because this run has no bus"
            ));
            return true;
        };
        // An older library operator names no topic, and the browser
        // then browses and starts nothing. The line in the pod log is
        // the only sign of the gap.
        if self.play_topic.is_empty() {
            self.log.line(format!(
                "{asked}: sent nothing, because the operator named no play topic"
            ));
            return true;
        }
        let clock = match self.position_clock.issue(
            crate::catalog::progress::Version::now(),
            self.source.observed_position(),
        ) {
            Ok(clock) => clock,
            Err(error) => {
                self.log.line(format!("cannot start playback: {error}"));
                return false;
            }
        };
        // A request is an event, so it is not retained: a broker that
        // held the last one would replay it to the operator on every
        // reconnect.
        bus.publish(
            &self.play_topic,
            play::payload(
                library,
                &items,
                &people,
                &identity,
                start,
                next.as_ref(),
                &clock,
            ),
            false,
        );
        self.log.line(format!(
            "{asked}: sent a request for {files} on {}",
            self.play_topic
        ));
        true
    }

    // The strip the browser draws over whatever screen is on the stack,
    // or nothing while the shade is down. No screen draws it, so every
    // screen carries it in the same place. The field is the search
    // wall's own, read off the top screen.
    fn strip(&self) -> Option<views::clock::strip::Strip<'_>> {
        // Focus falls back to the glass where no circles are drawn, so the
        // mark never goes around nothing.
        let focus = match self.circles() {
            true => self.strip_focus,
            false => views::clock::strip::Target::Glass,
        };
        (!self.asleep()).then(|| views::clock::strip::Strip {
            time: self.time,
            side: match self.top().titled() {
                true => views::clock::strip::Side::Left,
                false => views::clock::strip::Side::Right,
            },
            ink: match self.top().titled() {
                true => self.grounding.footing().ink,
                false => Ink::black(),
            },
            field: self.top().field(),
            focus: self.on_strip.then_some(focus),
            viewers: match self.nobody_watching() {
                true => vec![audience::Viewer::nobody()],
                false => self.audience.viewers(self.clock),
            },
            asking: self.nobody_watching(),
            filling: self.ring(),
            faces: &self.faces,
        })
    }

    // Whether the strip draws the circles of the room: where somebody is
    // watching, or nobody is and the "?" circle stands for them, and no
    // search field stands over the same band.
    fn circles(&self) -> bool {
        (self.nobody_watching() || !self.audience.current(self.clock).is_empty())
            && self.top().field().is_none()
    }

    // Whether the strip draws the one "?" circle in place of the room:
    // the browser knows people, nobody is watching (an answer of nobody,
    // or a lapsed one), and the picker is not up. It is the way back to
    // the picker for a person who answered nobody. A browser that knows
    // no people never asks and would raise an empty picker, so it draws
    // none, the way the people key moves nothing there. Under the picker
    // the strip draws no circles.
    fn nobody_watching(&self) -> bool {
        self.picker.is_none()
            && !self.audience.known().is_empty()
            && self.audience.current(self.clock).is_empty()
    }

    // Put the browser's focus on the strip, at the glass, which is where a
    // screen hands focus up to.
    fn enter_strip(&mut self) {
        self.on_strip = true;
        self.strip_focus = views::clock::strip::Target::Glass;
    }

    // Give focus back to the screen, and leave the strip at the glass for
    // the next press that reaches it.
    fn leave_strip(&mut self) {
        self.on_strip = false;
        self.strip_focus = views::clock::strip::Target::Glass;
    }

    // One press while the strip holds focus. Left from the glass reaches
    // the circles of the room, where there are any, and right returns to
    // the glass. Select on the circles asks who is watching again, with the
    // room already chosen, and with nobody chosen from the "?" circle. Select on the glass opens the search wall with
    // the grid, or shows the grid on a search wall. Down gives focus back
    // to the screen. A word that edits the field types into it on a search
    // wall and gives focus back with it. Every other word moves nothing.
    fn on_strip(&mut self, name: &str) -> bool {
        use views::clock::strip::Target;
        match (name, self.strip_focus) {
            ("left", Target::Glass) if self.circles() => {
                self.strip_focus = Target::Circles;
                true
            }
            ("right", Target::Circles) => {
                self.strip_focus = Target::Glass;
                true
            }
            ("enter", Target::Circles) => {
                self.raise_picker();
                true
            }
            ("enter", _) => {
                match self.top().searching() {
                    true => {
                        self.leave_strip();
                        let top = self.stack.last_mut().unwrap_or(&mut self.home);
                        top.show_grid();
                        self.did("showed the keyboard grid");
                    }
                    false => self.search("", true),
                }
                true
            }
            // A search wall with no hit and no grid has nowhere under the
            // field for focus to go, so down moves nothing there.
            ("down", _) if self.top().bare_search() => false,
            ("down", _) => {
                self.leave_strip();
                true
            }
            _ if views::field::edits(name) && self.top().searching() => {
                self.leave_strip();
                self.on_screen(name)
            }
            _ => false,
        }
    }

    // One press the screen on top takes. An up the screen answers
    // `Still` to moved nothing there, so it puts focus on the strip.
    fn on_screen(&mut self, name: &str) -> bool {
        let top = self.stack.last_mut().unwrap_or(&mut self.home);
        let step = top.key(name, &mut self.source);
        let still = matches!(step, Step::Still);
        self.step(step);
        if still && name == "up" {
            self.enter_strip();
            return true;
        }
        !still
    }
}

impl<S: Source, A: Art> Screen for Browser<S, A> {
    // Nothing on the screen emits a message; a remote's presses
    // arrive as keys, and the type says so.
    type Message = Infallible;

    // The shade means dark, so a sleeping browser clears to black and
    // not to the theme ground.
    fn background(&self) -> Color {
        if self.asleep() {
            return Color::BLACK;
        }
        look::BACKGROUND
    }

    fn key(&mut self, name: &str) -> bool {
        self.press(name, None)
    }

    // Art that landed changes the frame and not the rows, so a
    // delivery redraws what is already read and only a changed source
    // re-reads the screen. A home page the reader answered lands here too,
    // and it is a frame to draw.
    fn pump(&mut self, at: f64) -> bool {
        // The clock moves here as well as on a frame, because a covered
        // browser draws none: a wake that arrived under a film would
        // otherwise start the exit at the second of the last frame before
        // the film, which is already spent.
        self.clock = at;
        let folded = self.drain_bus();
        let relisted = self.follow_people();
        let delivered = self.store.get_mut().delivered();
        let landed = self.landed_home();
        let told = self.landed_biographies();
        let heard = self.landed_dialogue();
        let counted = self.count_landed();
        // The source names what changed. A catalog change, and a progress
        // change no play names, go through the policy, which reads the whole
        // screen at once on a shown screen and holds the read on a hidden
        // one. A play the progress store names is read for the works the
        // screen draws and nothing else (`live.rs`), so a film's position,
        // which moves once a second for two hours, never reads a whole
        // screen.
        let change = self.source.changed();
        self.refresh.changed(change);
        let touched = self.source.touched();
        let retold = self.source.recommendations_touched();
        let due = self.refresh.due();
        if due.catalog() {
            // A change marks the home page behind whether or not a page
            // covers it, because back pops to the home page with no read of
            // its own.
            self.home_stale = true;
            self.reread_top();
            return true;
        }
        let caught_up = due.progress() && self.progress_again();
        let live = self.touch(&touched) | self.retold(&retold);
        let offered = self.offer_after_the_film();
        // A home page behind the audience it was read for is asked for
        // here, so a run that names an audience and takes no press still
        // draws the continue-watching row. A read already in flight is left
        // to land, because the ask would otherwise repeat on every pass of
        // the loop.
        // The policy gates this ask too. It is the second way a read
        // starts, and a hidden screen must start neither.
        let refreshed = self.refresh.shown() && !self.reader.reading() && self.refresh_home();
        let row = self.refresh.shown() && !self.reader.reading() && self.refresh_row();
        let asked = self.ask();
        folded
            || relisted
            || delivered
            || landed
            || told
            || heard
            || counted
            || caught_up
            || live
            || offered
            || refreshed
            || row
            || asked
    }

    // The page's backdrop is decoded at the logical size of the window,
    // and the store scales every ask to the panel and bounds its memory
    // by the panel's size.
    fn scaled(&mut self, logical: (u32, u32), scale: f32) {
        self.page = logical;
        self.scale = scale;
        let physical = (
            (logical.0 as f32 * scale).round() as u32,
            (logical.1 as f32 * scale).round() as u32,
        );
        self.store.get_mut().scaled(physical, scale);
        views::pixels::state(scale);
        self.recut();
    }

    // The source, the art store, the home page's reader, the reader of the
    // biographies, the bus, and the watch on the `Person` list deliver on
    // threads of their own, so each takes the handle that wakes the loop.
    fn wake_by(&mut self, wake: Waker) {
        self.source.wake_by(wake.clone());
        if let Some(people) = &self.people {
            people.wake_by(wake.clone());
        }
        if let Some(bus) = &self.bus {
            bus.wake_on_delivery(wake.clone());
        }
        self.reader.wake_by(wake.clone());
        self.biographies.wake_by(wake.clone());
        self.store.get_mut().wake_by(wake);
    }

    fn art_counts(&self) -> ArtCounts {
        self.store.borrow().counts()
    }

    fn art_cache_bytes(&self) -> Option<usize> {
        self.store.borrow().cache_bytes()
    }

    // The size of the source's search index, for the stats line. A
    // source with no index answers nothing, and the line leaves the
    // numbers out.
    fn index_size(&mut self) -> Option<Size> {
        self.source.index_size()
    }

    // The clock is read here alone, so the rest is measured on the same
    // clock the harness drives every frame with.
    fn tick(&mut self, at: f64) {
        self.clock = at;
        // The return the film's end marked starts here, on the clock
        // of the frame this tick belongs to, so its whole length runs
        // on frames a person sees.
        if std::mem::take(&mut self.returning) {
            self.presented();
        }
        self.ask();
        self.time = clock::now();
        self.minute = Some(at + clock::seconds_to_next_minute());
        if self.loading.as_ref().is_some_and(|state| state.done(at)) {
            self.loading = None;
        }
        if self.lights.is_some_and(|state| state.done(at)) {
            self.lights = None;
        }
        self.filling.settle(at);
        if self.rest.is_some_and(|due| at >= due) {
            self.rest = None;
            self.prefetch();
        }
        // Anything that moved focus or a scroll since the last frame without
        // a press, such as a re-read or the picker the ask raised, lands
        // where it is now.
        self.follow(None);
        self.ask_for_the_ground();
    }

    fn view(&self) -> Element<'_, Self::Message, Theme, Renderer> {
        // The shade is down, so the frame is the clear color and nothing over
        // it. The screen and its focus are held for the wake.
        let Some(strip) = self.strip() else {
            return Space::new().width(Length::Fill).height(Length::Fill).into();
        };

        let curtain = self.loading.as_ref().map(|state| state.curtain(self.clock));
        let screen = self.top().view(
            &self.store,
            &self.faces,
            screens::Drawing {
                footing: self.grounding.footing(),
                curtain,
                held: !self.on_strip,
                at: self.clock,
                now: self.time,
            },
        );
        // The outline draws over the layer that holds focus and under every
        // layer over that one, so the dim of the room covers an outline on
        // the page, and the picker covers the page's outline.
        let drawn = self.drawn();
        let outlined = |layer: outline::Layer| {
            drawn.filter(|drawn| drawn.layer == layer).map(|drawn| {
                canvas(views::outline::Outline {
                    around: drawn.around,
                    color: drawn.color,
                })
                .width(Length::Fill)
                .height(Length::Fill)
                .into()
            })
        };

        // The dim of the room is the frame's layer and not a page's, so
        // the home page, a wall, and a title's page all go down the same
        // way: a `Play` the browser did not start arrives while any of
        // them is showing. The dim covers the screen and the art the
        // curtain drew again over it, and the curtain's own front draws
        // over the dim, so the room goes down while the logo keeps the
        // brightness it pulses at.
        let mut layers = vec![screen];
        layers.extend(outlined(outline::Layer::Screen));
        let footing = self.grounding.footing();
        let titled = self.top().titled();
        let mut strip = vec![
            canvas(strip)
                .width(Length::Fill)
                .height(Length::Fill)
                .into(),
        ];
        strip.extend(outlined(outline::Layer::Strip));
        // The strip draws on the page color of a title's page, so it goes
        // down with the room and rises with the page. On every other screen
        // it is over the dim, on its own black band.
        if titled {
            layers.append(&mut strip);
            if footing.risen < 1.0 {
                layers.push(views::layers::dim(footing.risen));
            }
        }
        let level = self.room();
        if level < 1.0 {
            layers.push(views::layers::dim(level));
        }
        if let Some(front) =
            curtain.and_then(|curtain| self.top().front(&self.store, footing, curtain, self.clock))
        {
            layers.push(front);
        }
        layers.append(&mut strip);
        if self.hidden() {
            layers.push(views::layers::dim(0.0));
        }
        if let Some(picker) = self.picker_layer() {
            layers.push(
                canvas(picker)
                    .width(Length::Fill)
                    .height(Length::Fill)
                    .into(),
            );
        }
        if let Some(picker) = self.recommend_layer() {
            layers.push(
                canvas(picker)
                    .width(Length::Fill)
                    .height(Length::Fill)
                    .into(),
            );
        }
        layers.extend(outlined(outline::Layer::Picker));
        if let Some(row) = self.level.row(self.clock) {
            layers.push(canvas(row).width(Length::Fill).height(Length::Fill).into());
        }
        Stack::with_children(layers)
            .width(Length::Fill)
            .height(Length::Fill)
            .into()
    }

    // Every view here is still until something changes it, and the
    // source wakes the loop itself, so an idle browser schedules nothing
    // and the loop waits on events.
    //
    // Seven things schedule a frame: the end of a rest; the ground of a
    // page, which names the second its words draw while it is on its way and
    // asks for every frame of the rise when it lands; every frame of
    // the loading state and of the lights beside it, which answer now on
    // every ask so the mark pulses and the room dims at the loop's own
    // floor rate; the volume row, which asks for a frame through each of
    // its fades and names the second it starts to leave through the hold
    // between them; the focus outline, which asks for every frame of a
    // motion, a breath, and a breath's release, and names the second the
    // next breath starts between them; the mark of a catalog that is still
    // arriving, which asks for a few frames a second while it shows; and
    // the clock, which asks for the second the minute turns. No read waits
    // for a second of its own: a change wakes the loop and is read on that
    // pass. Nothing under a film schedules a frame, because those frames
    // would draw a black shade nobody sees.
    fn covered(&self) -> bool {
        self.refresh.covered()
    }

    fn next_frame(&self, at: f64) -> Option<f64> {
        let drawing = !self.refresh.asleep();
        let loading = (drawing && self.loading.is_some()).then_some(at);
        let lights = (drawing && self.lights.is_some()).then_some(at);
        let level = drawing.then(|| self.level.next_frame(at)).flatten();
        let minute = drawing.then_some(self.minute).flatten();
        let outline = self.outline_frame(at);
        let filling = self
            .refresh
            .shown()
            .then(|| self.filling.next_frame(at))
            .flatten();
        let ground = drawing.then(|| self.grounding.next_frame(at)).flatten();
        [
            loading, lights, level, outline, minute, filling, ground, self.rest,
        ]
        .into_iter()
        .flatten()
        .min_by(f64::total_cmp)
    }
}

#[cfg(test)]
mod tests;
