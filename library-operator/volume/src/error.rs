//! What can go wrong at a volume.

use std::error;
use std::fmt;
use std::io;
use std::path::{Path, PathBuf};

#[derive(Debug)]
#[non_exhaustive]
pub enum Error {
    Io {
        path: PathBuf,
        source: io::Error,
    },
    /// The path is not one that the function is for.
    Refused(String),
    /// The file has fields that this version does not know, and a write would
    /// lose them.
    Unknown {
        file: String,
        fields: Vec<String>,
    },
    Yaml {
        file: String,
        line: usize,
        message: String,
    },
    /// Another writer changed the file each time.
    Raced(PathBuf),
    /// An error of the caller's own, from a closure.
    Other(Box<dyn error::Error + Send + Sync>),
}

impl Error {
    pub fn other(error: impl Into<Box<dyn error::Error + Send + Sync>>) -> Self {
        Self::Other(error.into())
    }

    /// Whether a file or a folder is not there.
    pub fn not_found(&self) -> bool {
        matches!(self, Self::Io { source, .. } if source.kind() == io::ErrorKind::NotFound)
    }

    pub(crate) fn io(path: &Path, source: io::Error) -> Self {
        Self::Io {
            path: path.to_owned(),
            source,
        }
    }

    pub(crate) fn refused(doing: &str, path: &Path, why: impl fmt::Display) -> Self {
        Self::Refused(format!("refusing to {doing} {}: {why}", path.display()))
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Io { path, source } => write!(f, "{}: {source}", path.display()),
            Self::Refused(why) => f.write_str(why),
            Self::Unknown { file, fields } => write!(
                f,
                "refusing to write {file}: it has fields that this version does not know: {}",
                fields.join(", ")
            ),
            Self::Yaml {
                file,
                line,
                message,
            } => write!(f, "reading line {line} of {file}: {message}"),
            Self::Raced(path) => write!(
                f,
                "writing {}: another writer changed the file on every try",
                path.display()
            ),
            Self::Other(error) => error.fmt(f),
        }
    }
}

impl error::Error for Error {
    fn source(&self) -> Option<&(dyn error::Error + 'static)> {
        match self {
            Self::Io { source, .. } => Some(source),
            Self::Other(error) => error.source(),
            _ => None,
        }
    }
}

/// Adds the path to an error of the system.
pub(crate) trait At<T> {
    fn at(self, path: &Path) -> Result<T, Error>;
}

impl<T> At<T> for io::Result<T> {
    fn at(self, path: &Path) -> Result<T, Error> {
        self.map_err(|source| Error::io(path, source))
    }
}
