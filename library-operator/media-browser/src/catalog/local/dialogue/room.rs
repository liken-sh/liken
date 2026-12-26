// The space the index may take. Its volume is that of the scaled art too, whose
// cache stops at the first write that fails, so the index gives way in two
// steps: first it stops growing, and then it is deleted.

use std::path::Path;

/// What the free space of the index's volume allows.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum Room {
    /// The index may grow.
    Ample,
    /// The index stays as large as it is. It still answers, and rows still
    /// leave it.
    Short,
    /// The index has to go.
    Gone,
}

/// The free space the index leaves, and what it allowed at the last look.
pub(super) struct Volume {
    reserve: u64,
    room: Room,
}

impl Volume {
    pub fn new(reserve: u64) -> Self {
        Self {
            reserve,
            room: Room::Ample,
        }
    }

    // Below a quarter of the reserve, 48 MiB of the default, the index is
    // deleted. The index stops its own growth at the reserve, so only
    // something else on the volume brings the free space this low, and
    // that needs the space more. A removal writes up to 40 MiB
    // of log before it gives any space back, which still fits above the
    // floor. The
    // distance to the reserve also keeps an index from coming and going:
    // one that is built again stops at the reserve, and the rest of the
    // volume has to grow by three quarters of it to delete that one.
    fn floor(&self) -> u64 {
        self.reserve / 4
    }

    // An index that stopped grows again once a little more than the reserve
    // is free, 16 MiB of the default. Its own log comes and goes by up to
    // 10 MiB, which would otherwise start and stop it at every pass.
    fn resume(&self) -> u64 {
        self.reserve.saturating_add(self.reserve / 32)
    }

    /// What the free space allowed at the last look.
    pub fn room(&self) -> Room {
        self.room
    }

    /// What this much free space allows. A change is logged, because a
    /// search that finds titles only looks the same whether nothing says
    /// the line or nothing could be indexed.
    pub fn look(&mut self, free: Option<u64>) -> Room {
        let needed = match self.room {
            Room::Ample => self.reserve,
            Room::Short | Room::Gone => self.resume(),
        };
        let room = match free {
            Some(free) if free < self.floor() => Room::Gone,
            Some(free) if free < needed => Room::Short,
            // A volume that does not say is written to, and a write that
            // fails is an error of its own.
            _ => Room::Ample,
        };
        if room != self.room {
            eprintln!(
                "media-browser: {}",
                self.told(room, free.unwrap_or_default())
            );
        }
        self.room = room;
        crate::metrics::record_dialogue_short(room != Room::Ample);
        room
    }

    fn told(&self, room: Room, free: u64) -> String {
        let (free, reserve, floor) = (free >> 20, self.reserve >> 20, self.floor() >> 20);
        match room {
            Room::Ample => {
                format!("the volume of the dialogue index has {free} MiB free, so the index grows")
            }
            Room::Short => format!(
                "the volume of the dialogue index has {free} MiB free, less than the {reserve} MiB \
                 that the index leaves free, so no more dialogue is indexed until the volume has more \
                 space"
            ),
            Room::Gone => format!(
                "the volume of the dialogue index has {free} MiB free, less than {floor} MiB, so \
                 the index is deleted and a search finds titles only until the volume has more \
                 space"
            ),
        }
    }
}

/// The free bytes of the volume that holds this file.
pub(super) fn free(file: &Path) -> Option<u64> {
    let directory = file.parent().unwrap_or(Path::new("/"));
    let volume = rustix::fs::statvfs(directory).ok()?;
    Some(volume.f_bavail.saturating_mul(volume.f_frsize))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_free_space_stops_the_index_and_then_deletes_it() {
        let mut volume = Volume::new(800);
        let looks = [
            (Some(800), Room::Ample),
            (Some(799), Room::Short),
            // The log of the index itself went away, which is no room.
            (Some(824), Room::Short),
            (Some(200), Room::Short),
            (Some(199), Room::Gone),
            (Some(824), Room::Short),
            (Some(825), Room::Ample),
            (Some(800), Room::Ample),
            (None, Room::Ample),
        ];
        for (free, room) in looks {
            assert_eq!(volume.look(free), room, "{free:?}");
        }
    }

    #[test]
    fn a_volume_says_what_it_has_free() {
        let dir = tempfile::TempDir::new().unwrap();
        assert!(free(&dir.path().join("index.db")).is_some());
        assert_eq!(free(&dir.path().join("missing/index.db")), None);
    }
}
