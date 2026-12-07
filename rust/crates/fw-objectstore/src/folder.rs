//! The `folder` driver: a file per value under one folder, a key's `/` being folders. A put writes
//! a hidden temporary file beside the target and renames it into place, so a reader sees the old
//! value or the new one. A non-default content type is stored beside the value in
//! `.<name>.content-type`. Keys cannot start a segment with a dot (see [`crate::check_key`]), so
//! temporary and metadata files never collide with a key and a key cannot leave the folder.

use std::error::Error;
use std::io::{self, ErrorKind};
use std::path::{Path, PathBuf};

use fw_core::BoxFuture;
use tokio::fs;

use crate::key::check_key;
use crate::store::{
    DEFAULT_CONTENT_TYPE, MAX_CONTENT_TYPE_LENGTH, ObjectStore, ObjectStoreError, StoredObject,
    check_content_type, check_put_object, content_type_or_default,
};

/// Values as files. Build it with [`crate::FolderStore`], which applies the environment guard.
pub struct FolderObjectStore {
    name: String,
    /// The folder's real path (symbolic links resolved).
    root: PathBuf,
    max_bytes: usize,
}

impl FolderObjectStore {
    /// A store over `root`, which must be a real path (the result of `canonicalize`).
    #[must_use]
    pub fn new(name: impl Into<String>, root: PathBuf, max_bytes: usize) -> Self {
        Self {
            name: name.into(),
            root,
            max_bytes,
        }
    }

    /// Every key is checked, so the path is under the root and always has a parent folder.
    fn target(&self, key: &str) -> Result<(PathBuf, PathBuf), ObjectStoreError> {
        check_key(key)?;
        let target = self.root.join(key);
        let dir = target.parent().unwrap_or(&self.root).to_path_buf();
        Ok((target, dir))
    }

    fn type_file(target: &Path) -> PathBuf {
        let name = target
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or_default();
        target.with_file_name(format!(".{name}.content-type"))
    }

    fn failed(
        &self,
        what: &str,
        key: &str,
        e: impl Error + Send + Sync + 'static,
    ) -> ObjectStoreError {
        ObjectStoreError::failed_by(
            format!("object store '{}': cannot {what} '{key}'", self.name),
            e,
        )
    }

    /// A folder reached through a symbolic link could lead outside the store, so it is refused.
    async fn refuse_links(&self, dir: &Path) -> Result<(), ObjectStoreError> {
        let real = fs::canonicalize(dir).await.map_err(|e| {
            ObjectStoreError::failed_by(
                format!(
                    "object store '{}': cannot resolve '{}'",
                    self.name,
                    dir.display()
                ),
                e,
            )
        })?;
        if real.starts_with(&self.root) {
            Ok(())
        } else {
            Err(ObjectStoreError::failed(format!(
                "object store '{}': '{}' leads outside the store folder",
                self.name,
                dir.display()
            )))
        }
    }

    async fn atomic_replace(
        &self,
        dir: &Path,
        target: &Path,
        content: &[u8],
        what: &str,
        key: &str,
    ) -> Result<(), ObjectStoreError> {
        let tmp = dir.join(format!(".tmp-{:032x}", rand::random::<u128>()));
        let written = async {
            fs::write(&tmp, content).await?;
            fs::rename(&tmp, target).await
        }
        .await;
        if let Err(e) = written {
            if let Err(cleanup) = fs::remove_file(&tmp).await
                && cleanup.kind() != ErrorKind::NotFound
            {
                tracing::debug!(error = %cleanup, "cannot remove a temporary file");
            }
            return Err(self.failed(what, key, e));
        }
        Ok(())
    }

    async fn write(
        &self,
        key: &str,
        content: &[u8],
        content_type: &str,
    ) -> Result<(), ObjectStoreError> {
        let (target, dir) = self.target(key)?;
        fs::create_dir_all(&dir)
            .await
            .map_err(|e| self.failed("write", key, e))?;
        self.refuse_links(&dir).await?;
        self.atomic_replace(&dir, &target, content, "write", key)
            .await?;
        let ct = content_type_or_default(content_type);
        let meta = Self::type_file(&target);
        if ct == DEFAULT_CONTENT_TYPE {
            match fs::remove_file(&meta).await {
                Ok(()) => {}
                Err(e) if e.kind() == ErrorKind::NotFound => {}
                Err(e) => return Err(self.failed("write the content type of", key, e)),
            }
        } else {
            self.atomic_replace(&dir, &meta, ct.as_bytes(), "write the content type of", key)
                .await?;
        }
        Ok(())
    }

    /// Whether there is a regular file at the key (a symbolic link at the key itself is not one).
    async fn is_value(&self, target: &Path) -> Result<bool, io::Error> {
        match fs::symlink_metadata(target).await {
            Ok(meta) => Ok(meta.is_file()),
            Err(e) if matches!(e.kind(), ErrorKind::NotFound | ErrorKind::NotADirectory) => {
                Ok(false)
            }
            Err(e) => Err(e),
        }
    }

    async fn read_content_type(
        &self,
        target: &Path,
        key: &str,
    ) -> Result<String, ObjectStoreError> {
        let meta = Self::type_file(target);
        let bytes = match fs::read(&meta).await {
            Ok(b) => b,
            Err(e) if e.kind() == ErrorKind::NotFound => return Ok(DEFAULT_CONTENT_TYPE.to_owned()),
            Err(e) => return Err(self.failed("read the content type of", key, e)),
        };
        if bytes.len() > MAX_CONTENT_TYPE_LENGTH {
            return Err(ObjectStoreError::failed(format!(
                "object store '{}': the content type file of '{key}' does not hold a content type",
                self.name
            )));
        }
        let Ok(ct) = String::from_utf8(bytes) else {
            return Err(ObjectStoreError::failed(format!(
                "object store '{}': the content type file of '{key}' does not hold a content type",
                self.name
            )));
        };
        if ct.is_empty() || check_content_type(&ct).is_err() {
            return Err(ObjectStoreError::failed(format!(
                "object store '{}': the content type file of '{key}' does not hold a content type",
                self.name
            )));
        }
        Ok(ct)
    }

    async fn read(&self, key: &str) -> Result<Option<StoredObject>, ObjectStoreError> {
        let (target, dir) = self.target(key)?;
        if !self
            .is_value(&target)
            .await
            .map_err(|e| self.failed("read", key, e))?
        {
            return Ok(None);
        }
        self.refuse_links(&dir).await?;
        let size = match fs::metadata(&target).await {
            Ok(meta) => meta.len(),
            Err(e) if e.kind() == ErrorKind::NotFound => return Ok(None),
            Err(e) => return Err(self.failed("read", key, e)),
        };
        if size > self.max_bytes as u64 {
            return Err(ObjectStoreError::failed(format!(
                "object store '{}': '{key}' is {size} bytes, over the limit of {}",
                self.name, self.max_bytes
            )));
        }
        let bytes = match fs::read(&target).await {
            Ok(bytes) => bytes,
            Err(e) if e.kind() == ErrorKind::NotFound => return Ok(None),
            Err(e) => return Err(self.failed("read", key, e)),
        };
        let content_type = self.read_content_type(&target, key).await?;
        Ok(Some(StoredObject {
            content: bytes,
            content_type,
        }))
    }

    async fn remove(&self, key: &str) -> Result<(), ObjectStoreError> {
        let (target, dir) = self.target(key)?;
        if self
            .is_value(&target)
            .await
            .map_err(|e| self.failed("delete", key, e))?
        {
            self.refuse_links(&dir).await?;
            match fs::remove_file(&target).await {
                Ok(()) => {}
                Err(e) if e.kind() == ErrorKind::NotFound => {}
                Err(e) => return Err(self.failed("delete", key, e)),
            }
            match fs::remove_file(Self::type_file(&target)).await {
                Ok(()) => {}
                Err(e) if e.kind() == ErrorKind::NotFound => {}
                Err(e) => return Err(self.failed("delete the content type of", key, e)),
            }
        }
        Ok(())
    }
}

impl ObjectStore for FolderObjectStore {
    fn name(&self) -> &str {
        &self.name
    }

    fn put_object<'a>(
        &'a self,
        key: &'a str,
        content: &'a [u8],
        content_type: &'a str,
    ) -> BoxFuture<'a, Result<(), ObjectStoreError>> {
        Box::pin(async move {
            check_put_object(key, content, content_type, self.max_bytes)?;
            self.write(key, content, content_type).await
        })
    }

    fn get_object<'a>(
        &'a self,
        key: &'a str,
    ) -> BoxFuture<'a, Result<Option<StoredObject>, ObjectStoreError>> {
        Box::pin(self.read(key))
    }

    fn delete<'a>(&'a self, key: &'a str) -> BoxFuture<'a, Result<(), ObjectStoreError>> {
        Box::pin(self.remove(key))
    }
}
