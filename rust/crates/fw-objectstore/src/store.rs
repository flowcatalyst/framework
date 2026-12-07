//! The driver contract.

use std::error::Error;

use fw_core::BoxFuture;

use crate::key::check_key;

/// What went wrong with an operation.
#[derive(Debug, thiserror::Error)]
#[non_exhaustive]
pub enum ObjectStoreError {
    /// A key that is not allowed, or content over the store's size limit. Nothing was stored.
    #[error("{0}")]
    Argument(String),
    /// The store could not be read or written, or holds a value over its size limit. The message
    /// names the store and key. The framework does not retry.
    #[error("{message}")]
    Failed {
        /// What failed.
        message: String,
        /// The cause, when there is one.
        #[source]
        source: Option<Box<dyn Error + Send + Sync>>,
    },
}

impl ObjectStoreError {
    /// A failure with no underlying error.
    pub fn failed(message: impl Into<String>) -> Self {
        Self::Failed {
            message: message.into(),
            source: None,
        }
    }

    /// A failure with its cause.
    pub fn failed_by(
        message: impl Into<String>,
        source: impl Error + Send + Sync + 'static,
    ) -> Self {
        Self::Failed {
            message: message.into(),
            source: Some(Box::new(source)),
        }
    }
}

/// Default content type of a value stored without one.
pub const DEFAULT_CONTENT_TYPE: &str = "application/octet-stream";

/// Maximum length of a content type, in characters.
pub const MAX_CONTENT_TYPE_LENGTH: usize = 255;

/// A stored value with its media type.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct StoredObject {
    /// The object's raw bytes.
    pub content: Vec<u8>,
    /// The media type (`application/octet-stream` when stored without one).
    pub content_type: String,
}

impl StoredObject {
    /// Creates an object with the given bytes and content type (`""` means [`DEFAULT_CONTENT_TYPE`]).
    #[must_use]
    pub fn new(content: Vec<u8>, content_type: impl Into<String>) -> Self {
        Self {
            content,
            content_type: content_type.into(),
        }
    }
}

/// Validates a content type: `""` (meaning default), or a printable-ASCII RFC 2045/7231 media
/// type (`type/subtype[; param=value]*`) at most [`MAX_CONTENT_TYPE_LENGTH`] bytes.
///
/// # Errors
///
/// [`ObjectStoreError::Argument`] when invalid.
pub fn check_content_type(ct: &str) -> Result<(), ObjectStoreError> {
    if ct.is_empty() {
        return Ok(());
    }
    if ct.len() > MAX_CONTENT_TYPE_LENGTH {
        return Err(ObjectStoreError::Argument(format!(
            "a content type is at most {MAX_CONTENT_TYPE_LENGTH} characters, was {}",
            ct.len()
        )));
    }
    if !ct.bytes().all(|b| (0x20..=0x7e).contains(&b)) {
        return Err(ObjectStoreError::Argument(
            "a content type must be printable ASCII".to_owned(),
        ));
    }
    let mut parts = ct.split(';');
    let main = parts.next().unwrap_or_default().trim();
    let Some((ty, sub)) = main.split_once('/') else {
        return Err(ObjectStoreError::Argument(format!(
            "'{ct}' is not a media type"
        )));
    };
    if !is_mime_token(ty) || !is_mime_token(sub) {
        return Err(ObjectStoreError::Argument(format!(
            "'{ct}' is not a media type"
        )));
    }
    let mut seen_params = Vec::new();
    for raw_param in parts {
        let param = raw_param.trim();
        if param.is_empty() {
            return Err(ObjectStoreError::Argument(format!(
                "'{ct}' is not a media type"
            )));
        }
        let Some((name, val)) = param.split_once('=') else {
            return Err(ObjectStoreError::Argument(format!(
                "'{ct}' is not a media type"
            )));
        };
        let name = name.trim();
        let val = val.trim();
        if !is_mime_token(name) || val.is_empty() {
            return Err(ObjectStoreError::Argument(format!(
                "'{ct}' is not a media type"
            )));
        }
        let lower = name.to_ascii_lowercase();
        if seen_params.contains(&lower) {
            return Err(ObjectStoreError::Argument(format!(
                "'{ct}' has duplicate media type parameter '{name}'"
            )));
        }
        seen_params.push(lower);
        if val.starts_with('"') {
            if !is_quoted_string(val) {
                return Err(ObjectStoreError::Argument(format!(
                    "'{ct}' is not a media type"
                )));
            }
        } else if !is_mime_token(val) {
            return Err(ObjectStoreError::Argument(format!(
                "'{ct}' is not a media type"
            )));
        }
    }
    Ok(())
}

fn is_mime_token(s: &str) -> bool {
    !s.is_empty()
        && s.bytes().all(|b| {
            b.is_ascii_alphanumeric()
                || matches!(
                    b,
                    b'!' | b'#'
                        | b'$'
                        | b'%'
                        | b'&'
                        | b'\''
                        | b'*'
                        | b'+'
                        | b'-'
                        | b'.'
                        | b'^'
                        | b'_'
                        | b'`'
                        | b'|'
                        | b'~'
                )
        })
}

fn is_quoted_string(s: &str) -> bool {
    let bytes = s.as_bytes();
    if bytes.len() < 2 || bytes[0] != b'"' || bytes[bytes.len() - 1] != b'"' {
        return false;
    }
    let mut i = 1;
    while i < bytes.len() - 1 {
        if bytes[i] == b'\\' {
            if i + 1 >= bytes.len() - 1 {
                return false;
            }
            i += 2;
        } else if bytes[i] == b'"' {
            return false;
        } else {
            i += 1;
        }
    }
    true
}

/// Returns `ct`, or [`DEFAULT_CONTENT_TYPE`] when `ct` is empty.
#[must_use]
pub fn content_type_or_default(ct: &str) -> &str {
    if ct.is_empty() {
        DEFAULT_CONTENT_TYPE
    } else {
        ct
    }
}

/// A place to keep named byte values. Deliberately small: a key names one value; there is no
/// listing and no partial read, so every driver can honour it the same way.
///
/// Keys follow [`check_key`]. A key must not be both a value and the start of another key (`a` and
/// `a/b`): a folder cannot hold both, so do not rely on it with any driver.
///
/// Implementations are safe for concurrent use. A `put` replaces any earlier value completely and
/// a reader sees the old value or the new one, never a mixture.
pub trait ObjectStore: Send + Sync {
    /// The store's name in [`crate::ObjectStores`].
    fn name(&self) -> &str;

    /// Stores a value, replacing any value under the key (content type [`DEFAULT_CONTENT_TYPE`]).
    /// Empty content is a value.
    ///
    /// # Errors
    ///
    /// [`ObjectStoreError::Argument`] for a key that is not allowed or content over the size
    /// limit; [`ObjectStoreError::Failed`] when the store cannot be written.
    fn put<'a>(
        &'a self,
        key: &'a str,
        content: &'a [u8],
    ) -> BoxFuture<'a, Result<(), ObjectStoreError>> {
        self.put_object(key, content, "")
    }

    /// Stores a value with its content type (`""` stores [`DEFAULT_CONTENT_TYPE`]), replacing any
    /// earlier value and type.
    ///
    /// # Errors
    ///
    /// [`ObjectStoreError::Argument`] for an invalid key, invalid content type, or content over
    /// the size limit; [`ObjectStoreError::Failed`] when the store cannot be written.
    fn put_object<'a>(
        &'a self,
        key: &'a str,
        content: &'a [u8],
        content_type: &'a str,
    ) -> BoxFuture<'a, Result<(), ObjectStoreError>>;

    /// Reads a value: `None` when there is no value under the key.
    ///
    /// # Errors
    ///
    /// [`ObjectStoreError::Argument`] for a key that is not allowed; [`ObjectStoreError::Failed`]
    /// when the store cannot be read or the value is over the size limit.
    fn get<'a>(&'a self, key: &'a str) -> BoxFuture<'a, Result<Option<Vec<u8>>, ObjectStoreError>> {
        Box::pin(async move { Ok(self.get_object(key).await?.map(|o| o.content)) })
    }

    /// Reads a value with its content type: `None` when there is no value under the key.
    ///
    /// # Errors
    ///
    /// [`ObjectStoreError::Argument`] for a key that is not allowed; [`ObjectStoreError::Failed`]
    /// when the store cannot be read or the value is over the size limit.
    fn get_object<'a>(
        &'a self,
        key: &'a str,
    ) -> BoxFuture<'a, Result<Option<StoredObject>, ObjectStoreError>>;

    /// Removes a value. Removing a value that is not there is not an error.
    ///
    /// # Errors
    ///
    /// [`ObjectStoreError::Argument`] for a key that is not allowed; [`ObjectStoreError::Failed`]
    /// when the store cannot be written.
    fn delete<'a>(&'a self, key: &'a str) -> BoxFuture<'a, Result<(), ObjectStoreError>>;

    /// Releases what the store holds (a client, connections). Called once by
    /// [`crate::ObjectStores::close`] at shutdown; the default does nothing.
    fn close(&self) -> BoxFuture<'_, ()> {
        Box::pin(async {})
    }
}

/// Refuses content over the limit.
pub(crate) fn check_size(length: usize, max_bytes: usize) -> Result<(), ObjectStoreError> {
    if length > max_bytes {
        return Err(ObjectStoreError::Argument(format!(
            "content is {length} bytes, over the store's limit of {max_bytes}"
        )));
    }
    Ok(())
}

/// A key, content type, and content that may be put: the checks every driver makes first.
pub(crate) fn check_put_object(
    key: &str,
    content: &[u8],
    content_type: &str,
    max_bytes: usize,
) -> Result<(), ObjectStoreError> {
    check_key(key)?;
    check_content_type(content_type)?;
    check_size(content.len(), max_bytes)
}
