//! Durable push log trait and Memory / PostgreSQL (A1) / Redis Streams (A2) drivers.

use std::collections::BTreeMap;
use std::sync::Mutex;

use fw_core::{BoxFuture, ClientId};
use jiff::Timestamp;
use thiserror::Error;

/// One persisted push log entry.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PushEntry {
    /// Monotonically increasing log id (`>= 1`).
    pub id: u64,
    /// Concrete push topic.
    pub topic: String,
    /// Push event type.
    pub event_type: String,
    /// Owning client identifier, or `None` for the platform client (`_platform`).
    pub client: Option<String>,
    /// Compact JSON object text.
    pub data: String,
    /// Log timestamp.
    pub logged_at: Timestamp,
}

impl PushEntry {
    /// Reports whether a stream belonging to `stream_client` should receive this entry
    /// (push contract section 5: `_platform` sees everything; a client sees its own + platform pushes).
    #[must_use]
    pub fn visible_to(&self, stream_client: &str) -> bool {
        if stream_client == ClientId::platform().as_str() {
            return true;
        }
        match &self.client {
            None => true,
            Some(c) => c == stream_client,
        }
    }
}

/// Outcome of a replay query for a resuming stream.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ReplayOutcome {
    /// Deliver these matching entries in ascending id order.
    Events(Vec<PushEntry>),
    /// Emit a `reset` frame with `reason` (`"retention"` or `"unknown-id"`) and `latest`.
    Reset {
        /// Reset reason.
        reason: &'static str,
        /// Highest log id currently known.
        latest: u64,
    },
}

/// Errors produced by a push log driver.
#[derive(Debug, Error)]
#[error("{0}")]
pub struct PushLogError(pub String);

/// Durable push log backend (`memory`, `postgres`, or `redis`).
pub trait PushLog: Send + Sync {
    /// Appends a push entry and returns the assigned log id.
    fn append<'a>(
        &'a self,
        topic: String,
        event_type: String,
        client: Option<String>,
        compact_data: String,
        now: Timestamp,
    ) -> BoxFuture<'a, Result<PushEntry, PushLogError>>;

    /// Returns `(trimmed_id, latest_id)`: `trimmed_id` is the highest id removed by retention
    /// (0 when nothing trimmed); `latest_id` is the highest id present (0 when empty).
    fn bounds<'a>(&'a self) -> BoxFuture<'a, Result<(u64, u64), PushLogError>>;

    /// Reads all entries with `id > after_id` matching any topic in `topics` and visible to `client`,
    /// in ascending id order.
    fn read_after<'a>(
        &'a self,
        after_id: u64,
        topics: &'a [String],
        client: &'a str,
    ) -> BoxFuture<'a, Result<Vec<PushEntry>, PushLogError>>;

    /// Deletes entries logged before `cutoff` and returns the deleted count.
    fn trim_before<'a>(&'a self, cutoff: Timestamp) -> BoxFuture<'a, Result<u64, PushLogError>>;
}

/// Computes the replay outcome for a resuming stream given raw `last_event_id`
/// (push contract 6.2 step 2, sections 5 & 7, `conformance/push/replay.json`).
///
/// # Errors
///
/// Returns [`PushLogError`] if the underlying log cannot be queried.
pub async fn replay_for(
    log: &dyn PushLog,
    topics: &[String],
    client: &str,
    last_event_id: Option<&str>,
) -> Result<ReplayOutcome, PushLogError> {
    let Some(raw_id) = last_event_id else {
        return Ok(ReplayOutcome::Events(Vec::new()));
    };
    let (trimmed, latest) = log.bounds().await?;
    let parsed = parse_non_negative_u64(raw_id);
    let Some(after_id) = parsed else {
        return Ok(ReplayOutcome::Reset {
            reason: "unknown-id",
            latest,
        });
    };
    if after_id > latest {
        return Ok(ReplayOutcome::Reset {
            reason: "unknown-id",
            latest,
        });
    }
    if after_id < trimmed {
        return Ok(ReplayOutcome::Reset {
            reason: "retention",
            latest,
        });
    }
    if after_id == latest {
        return Ok(ReplayOutcome::Events(Vec::new()));
    }
    let entries = log.read_after(after_id, topics, client).await?;
    Ok(ReplayOutcome::Events(entries))
}

fn parse_non_negative_u64(s: &str) -> Option<u64> {
    if s.is_empty() || !s.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    s.parse::<u64>().ok()
}

struct MemState {
    entries: BTreeMap<u64, PushEntry>,
    trimmed: u64,
    latest: u64,
}

/// In-memory [`PushLog`] for tests and single-instance development.
pub struct MemoryPushLog {
    state: Mutex<MemState>,
}

impl Default for MemoryPushLog {
    fn default() -> Self {
        Self::new()
    }
}

impl MemoryPushLog {
    /// Creates an empty in-memory push log.
    #[must_use]
    pub fn new() -> Self {
        Self {
            state: Mutex::new(MemState {
                entries: BTreeMap::new(),
                trimmed: 0,
                latest: 0,
            }),
        }
    }

    /// Seeds explicit entries and trimmed watermark (for conformance testing).
    pub fn seed(&self, entries: Vec<PushEntry>, trimmed: u64) {
        if let Ok(mut st) = self.state.lock() {
            st.entries.clear();
            st.trimmed = trimmed;
            st.latest = trimmed;
            for e in entries {
                if e.id > st.latest {
                    st.latest = e.id;
                }
                st.entries.insert(e.id, e);
            }
        }
    }
}

impl PushLog for MemoryPushLog {
    fn append<'a>(
        &'a self,
        topic: String,
        event_type: String,
        client: Option<String>,
        compact_data: String,
        now: Timestamp,
    ) -> BoxFuture<'a, Result<PushEntry, PushLogError>> {
        Box::pin(async move {
            let mut st = self
                .state
                .lock()
                .map_err(|_| PushLogError("push log lock poisoned".to_owned()))?;
            st.latest += 1;
            let entry = PushEntry {
                id: st.latest,
                topic,
                event_type,
                client,
                data: compact_data,
                logged_at: now,
            };
            st.entries.insert(entry.id, entry.clone());
            Ok(entry)
        })
    }

    fn bounds<'a>(&'a self) -> BoxFuture<'a, Result<(u64, u64), PushLogError>> {
        Box::pin(async move {
            let st = self
                .state
                .lock()
                .map_err(|_| PushLogError("push log lock poisoned".to_owned()))?;
            Ok((st.trimmed, st.latest))
        })
    }

    fn read_after<'a>(
        &'a self,
        after_id: u64,
        topics: &'a [String],
        client: &'a str,
    ) -> BoxFuture<'a, Result<Vec<PushEntry>, PushLogError>> {
        Box::pin(async move {
            let st = self
                .state
                .lock()
                .map_err(|_| PushLogError("push log lock poisoned".to_owned()))?;
            let out = st
                .entries
                .range((after_id + 1)..)
                .map(|(_, e)| e)
                .filter(|e| topics.iter().any(|t| t == &e.topic) && e.visible_to(client))
                .cloned()
                .collect();
            Ok(out)
        })
    }

    fn trim_before<'a>(&'a self, cutoff: Timestamp) -> BoxFuture<'a, Result<u64, PushLogError>> {
        Box::pin(async move {
            let mut st = self
                .state
                .lock()
                .map_err(|_| PushLogError("push log lock poisoned".to_owned()))?;
            let to_remove: Vec<u64> = st
                .entries
                .iter()
                .filter(|(_, e)| e.logged_at < cutoff)
                .map(|(id, _)| *id)
                .collect();
            let count = to_remove.len() as u64;
            for id in to_remove {
                st.entries.remove(&id);
                if id > st.trimmed {
                    st.trimmed = id;
                }
            }
            Ok(count)
        })
    }
}

#[cfg(feature = "postgres")]
mod pg {
    use fw_core::{BoxFuture, MigrationFile, MigrationSet, ModuleId};
    use fw_db::Db;
    use jiff::Timestamp;

    use super::{PushEntry, PushLog, PushLogError};

    /// Module id of the push PostgreSQL migration set.
    pub const PUSH_MODULE_ID: ModuleId = ModuleId::of("push");

    /// Returns the migration set creating `fw_push_outbox` and `fw_push_log`.
    #[must_use]
    pub fn migration_set() -> MigrationSet {
        MigrationSet::new(
            PUSH_MODULE_ID,
            [MigrationFile::embedded(
                "V0001__create_push_tables.sql",
                include_bytes!("../migrations/V0001__create_push_tables.sql"),
            )],
        )
    }

    /// PostgreSQL push log driver A1 (`fw_push_outbox` + `fw_push_log`).
    pub struct PostgresPushLog {
        db: Db,
    }

    impl PostgresPushLog {
        /// Creates a PostgreSQL push log backed by `db`.
        #[must_use]
        pub const fn new(db: Db) -> Self {
            Self { db }
        }

        /// Relays pending rows from `fw_push_outbox` into `fw_push_log` in id order.
        ///
        /// # Errors
        ///
        /// Returns [`PushLogError`] on database error.
        pub async fn relay_batch(
            &self,
            limit: i64,
            now: Timestamp,
        ) -> Result<Vec<PushEntry>, PushLogError> {
            let mut tx = self
                .db
                .pool()
                .begin()
                .await
                .map_err(|e| PushLogError(e.to_string()))?;
            let outbox: Vec<(i64, String, String, Option<String>, String)> = sqlx::query_as(
                "SELECT id, topic, type, client, data FROM fw_push_outbox ORDER BY id ASC LIMIT $1 FOR UPDATE SKIP LOCKED",
            )
            .bind(limit)
            .fetch_all(&mut *tx)
            .await
            .map_err(|e| PushLogError(e.to_string()))?;

            if outbox.is_empty() {
                tx.commit().await.map_err(|e| PushLogError(e.to_string()))?;
                return Ok(Vec::new());
            }

            let max_row: (Option<i64>,) = sqlx::query_as("SELECT max(id) FROM fw_push_log")
                .fetch_one(&mut *tx)
                .await
                .map_err(|e| PushLogError(e.to_string()))?;
            let mut next_id = max_row.0.unwrap_or(0);
            let mut relayed = Vec::with_capacity(outbox.len());
            let mut outbox_ids = Vec::with_capacity(outbox.len());

            for (ob_id, topic, event_type, client, data) in outbox {
                next_id += 1;
                sqlx::query(
                    "INSERT INTO fw_push_log (id, topic, type, client, data, logged_at) VALUES ($1, $2, $3, $4, $5, $6)",
                )
                .bind(next_id)
                .bind(&topic)
                .bind(&event_type)
                .bind(&client)
                .bind(&data)
                .bind(fw_db::PgTimestamptz(now))
                .execute(&mut *tx)
                .await
                .map_err(|e| PushLogError(e.to_string()))?;
                outbox_ids.push(ob_id);
                relayed.push(PushEntry {
                    id: next_id.cast_unsigned(),
                    topic,
                    event_type,
                    client,
                    data,
                    logged_at: now,
                });
            }

            sqlx::query("DELETE FROM fw_push_outbox WHERE id = ANY($1)")
                .bind(&outbox_ids)
                .execute(&mut *tx)
                .await
                .map_err(|e| PushLogError(e.to_string()))?;
            tx.commit().await.map_err(|e| PushLogError(e.to_string()))?;
            Ok(relayed)
        }
    }

    impl PushLog for PostgresPushLog {
        fn append<'a>(
            &'a self,
            topic: String,
            event_type: String,
            client: Option<String>,
            compact_data: String,
            now: Timestamp,
        ) -> BoxFuture<'a, Result<PushEntry, PushLogError>> {
            Box::pin(async move {
                let mut tx = self
                    .db
                    .pool()
                    .begin()
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                sqlx::query("SELECT pg_advisory_xact_lock(7283719201)")
                    .execute(&mut *tx)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                let max_row: (Option<i64>,) = sqlx::query_as("SELECT max(id) FROM fw_push_log")
                    .fetch_one(&mut *tx)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                let id = max_row.0.unwrap_or(0) + 1;
                sqlx::query(
                    "INSERT INTO fw_push_log (id, topic, type, client, data, logged_at) VALUES ($1, $2, $3, $4, $5, $6)",
                )
                .bind(id)
                .bind(&topic)
                .bind(&event_type)
                .bind(&client)
                .bind(&compact_data)
                .bind(fw_db::PgTimestamptz(now))
                .execute(&mut *tx)
                .await
                .map_err(|e| PushLogError(e.to_string()))?;
                tx.commit().await.map_err(|e| PushLogError(e.to_string()))?;
                Ok(PushEntry {
                    id: id.cast_unsigned(),
                    topic,
                    event_type,
                    client,
                    data: compact_data,
                    logged_at: now,
                })
            })
        }

        fn bounds<'a>(&'a self) -> BoxFuture<'a, Result<(u64, u64), PushLogError>> {
            Box::pin(async move {
                let row: (Option<i64>, Option<i64>) =
                    sqlx::query_as("SELECT min(id), max(id) FROM fw_push_log")
                        .fetch_one(self.db.pool())
                        .await
                        .map_err(|e| PushLogError(e.to_string()))?;
                let trimmed = row
                    .0
                    .map(|min_id| min_id.saturating_sub(1).max(0).cast_unsigned())
                    .unwrap_or(0);
                let latest = row.1.map(|m| m.max(0).cast_unsigned()).unwrap_or(0);
                Ok((trimmed, latest))
            })
        }

        fn read_after<'a>(
            &'a self,
            after_id: u64,
            topics: &'a [String],
            client: &'a str,
        ) -> BoxFuture<'a, Result<Vec<PushEntry>, PushLogError>> {
            type PushRow = (
                i64,
                String,
                String,
                Option<String>,
                String,
                fw_db::PgTimestamptz,
            );
            Box::pin(async move {
                let rows: Vec<PushRow> = sqlx::query_as(
                    "SELECT id, topic, type, client, data, logged_at FROM fw_push_log \
                     WHERE id > $1 AND topic = ANY($2) ORDER BY id ASC",
                )
                .bind(i64::try_from(after_id).unwrap_or(i64::MAX))
                .bind(topics)
                .fetch_all(self.db.pool())
                .await
                .map_err(|e| PushLogError(e.to_string()))?;
                Ok(rows
                    .into_iter()
                    .map(|(id, topic, event_type, c, data, logged_at)| PushEntry {
                        id: id.max(0).cast_unsigned(),
                        topic,
                        event_type,
                        client: c,
                        data,
                        logged_at: logged_at.0,
                    })
                    .filter(|e| e.visible_to(client))
                    .collect())
            })
        }

        fn trim_before<'a>(
            &'a self,
            cutoff: Timestamp,
        ) -> BoxFuture<'a, Result<u64, PushLogError>> {
            Box::pin(async move {
                let res = sqlx::query("DELETE FROM fw_push_log WHERE logged_at < $1")
                    .bind(fw_db::PgTimestamptz(cutoff))
                    .execute(self.db.pool())
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                Ok(res.rows_affected())
            })
        }
    }
}

#[cfg(feature = "postgres")]
pub use pg::{PUSH_MODULE_ID, PostgresPushLog, migration_set};

#[cfg(feature = "redis")]
mod rd {
    use fw_core::BoxFuture;
    use fw_redis::RedisConnection;
    use jiff::Timestamp;
    use serde::{Deserialize, Serialize};

    use super::{PushEntry, PushLog, PushLogError};

    /// Redis Streams push log driver A2 (`XADD`/`XRANGE`/`XTRIM`).
    pub struct RedisPushLog {
        conn: RedisConnection,
        stream_key: String,
        seq_key: String,
        trimmed_key: String,
    }

    #[derive(Serialize, Deserialize)]
    struct StoredStreamEntry {
        id: u64,
        topic: String,
        event_type: String,
        client: Option<String>,
        data: String,
        #[serde(with = "fw_core::instant_serde")]
        logged_at: Timestamp,
    }

    impl RedisPushLog {
        /// Creates a Redis Streams push log using `prefix` (e.g. `"fw:push"`).
        #[must_use]
        pub fn new(conn: RedisConnection, prefix: impl Into<String>) -> Self {
            let p = prefix.into();
            Self {
                conn,
                stream_key: format!("{p}:stream"),
                seq_key: format!("{p}:seq"),
                trimmed_key: format!("{p}:trimmed"),
            }
        }
    }

    impl PushLog for RedisPushLog {
        fn append<'a>(
            &'a self,
            topic: String,
            event_type: String,
            client: Option<String>,
            compact_data: String,
            now: Timestamp,
        ) -> BoxFuture<'a, Result<PushEntry, PushLogError>> {
            Box::pin(async move {
                let mut mgr = self.conn.manager();
                let id: u64 = redis::cmd("INCR")
                    .arg(&self.seq_key)
                    .query_async(&mut mgr)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                let payload = serde_json::to_string(&StoredStreamEntry {
                    id,
                    topic: topic.clone(),
                    event_type: event_type.clone(),
                    client: client.clone(),
                    data: compact_data.clone(),
                    logged_at: now,
                })
                .map_err(|e| PushLogError(e.to_string()))?;
                let stream_id = format!("{id}-0");
                let _: String = redis::cmd("XADD")
                    .arg(&self.stream_key)
                    .arg(&stream_id)
                    .arg("v")
                    .arg(&payload)
                    .query_async(&mut mgr)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                Ok(PushEntry {
                    id,
                    topic,
                    event_type,
                    client,
                    data: compact_data,
                    logged_at: now,
                })
            })
        }

        fn bounds<'a>(&'a self) -> BoxFuture<'a, Result<(u64, u64), PushLogError>> {
            Box::pin(async move {
                let mut mgr = self.conn.manager();
                let latest: Option<u64> = redis::cmd("GET")
                    .arg(&self.seq_key)
                    .query_async(&mut mgr)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                let trimmed: Option<u64> = redis::cmd("GET")
                    .arg(&self.trimmed_key)
                    .query_async(&mut mgr)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                Ok((trimmed.unwrap_or(0), latest.unwrap_or(0)))
            })
        }

        fn read_after<'a>(
            &'a self,
            after_id: u64,
            topics: &'a [String],
            client: &'a str,
        ) -> BoxFuture<'a, Result<Vec<PushEntry>, PushLogError>> {
            Box::pin(async move {
                let mut mgr = self.conn.manager();
                let start = format!("{}-0", after_id + 1);
                let rows: Vec<(String, Vec<(String, String)>)> = redis::cmd("XRANGE")
                    .arg(&self.stream_key)
                    .arg(&start)
                    .arg("+")
                    .query_async(&mut mgr)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                let mut out = Vec::new();
                for (_, fields) in rows {
                    if let Some((_, json_str)) = fields.into_iter().find(|(k, _)| k == "v")
                        && let Ok(s) = serde_json::from_str::<StoredStreamEntry>(&json_str)
                    {
                        let entry = PushEntry {
                            id: s.id,
                            topic: s.topic,
                            event_type: s.event_type,
                            client: s.client,
                            data: s.data,
                            logged_at: s.logged_at,
                        };
                        if topics.iter().any(|t| t == &entry.topic) && entry.visible_to(client) {
                            out.push(entry);
                        }
                    }
                }
                Ok(out)
            })
        }

        fn trim_before<'a>(
            &'a self,
            cutoff: Timestamp,
        ) -> BoxFuture<'a, Result<u64, PushLogError>> {
            Box::pin(async move {
                let mut mgr = self.conn.manager();
                let rows: Vec<(String, Vec<(String, String)>)> = redis::cmd("XRANGE")
                    .arg(&self.stream_key)
                    .arg("-")
                    .arg("+")
                    .query_async(&mut mgr)
                    .await
                    .map_err(|e| PushLogError(e.to_string()))?;
                let mut deleted = 0_u64;
                let mut max_trimmed = 0_u64;
                for (sid, fields) in rows {
                    if let Some((_, json_str)) = fields.into_iter().find(|(k, _)| k == "v")
                        && let Ok(s) = serde_json::from_str::<StoredStreamEntry>(&json_str)
                        && s.logged_at < cutoff
                    {
                        let _: i64 = redis::cmd("XDEL")
                            .arg(&self.stream_key)
                            .arg(&sid)
                            .query_async(&mut mgr)
                            .await
                            .map_err(|e| PushLogError(e.to_string()))?;
                        deleted += 1;
                        if s.id > max_trimmed {
                            max_trimmed = s.id;
                        }
                    }
                }
                if max_trimmed > 0 {
                    let _: () = redis::cmd("SET")
                        .arg(&self.trimmed_key)
                        .arg(max_trimmed)
                        .query_async(&mut mgr)
                        .await
                        .map_err(|e| PushLogError(e.to_string()))?;
                }
                Ok(deleted)
            })
        }
    }
}

#[cfg(feature = "redis")]
pub use rd::RedisPushLog;
