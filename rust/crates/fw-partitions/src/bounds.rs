//! Pure partition interval, naming, bound, and advisory-lock functions (`docs/contracts/partitions.md`).

use std::fmt::{Display, Formatter, Result as FmtResult};
use std::sync::OnceLock;
use std::time::Duration;

use chrono::{DateTime, Datelike, NaiveDate, TimeZone, Utc};
use fw_core::tsid;
use regex::Regex;
use serde::{Deserialize, Serialize};

const TSID_INSTANT_SHIFT: u32 = 22;
const ADVISORY_KEY_SALT: &str = "fw-partitions:";
const NAME_SUFFIX_LEN: usize = 10; // len("_p20261101")

/// Width of one range partition (all intervals are in UTC).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Interval {
    /// One UTC calendar day (`00:00` to `00:00`).
    Day,
    /// One ISO week (Monday `00:00` UTC to next Monday).
    Week,
    /// One calendar month.
    Month,
    /// One calendar year (Jan 1 `00:00` UTC to next Jan 1).
    Year,
}

impl Interval {
    /// Lowercase contract label (`day`, `week`, `month`, `year`).
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Day => "day",
            Self::Week => "week",
            Self::Month => "month",
            Self::Year => "year",
        }
    }

    /// Start of the UTC interval containing `t`.
    pub fn start(self, t: DateTime<Utc>) -> DateTime<Utc> {
        let d = t.date_naive();
        let start_date = match self {
            Self::Day => d,
            Self::Week => {
                let offset = i64::from(d.weekday().num_days_from_monday());
                d - chrono::Duration::days(offset)
            }
            Self::Month =>
            {
                #[expect(
                    clippy::expect_used,
                    reason = "day 1 of any valid year/month is always valid"
                )]
                NaiveDate::from_ymd_opt(d.year(), d.month(), 1).expect("first of month")
            }
            Self::Year =>
            {
                #[expect(
                    clippy::expect_used,
                    reason = "Jan 1 of any valid year is always valid"
                )]
                NaiveDate::from_ymd_opt(d.year(), 1, 1).expect("first of year")
            }
        };
        #[expect(clippy::expect_used, reason = "UTC midnight is always valid")]
        Utc.from_utc_datetime(&start_date.and_hms_opt(0, 0, 0).expect("midnight"))
    }

    /// Start of the UTC interval immediately following `start`.
    pub fn next(self, start: DateTime<Utc>) -> DateTime<Utc> {
        let d = start.date_naive();
        let next_date = match self {
            Self::Day => d + chrono::Duration::days(1),
            Self::Week => d + chrono::Duration::days(7),
            Self::Month => {
                let (y, m) = if d.month() == 12 {
                    (d.year() + 1, 1)
                } else {
                    (d.year(), d.month() + 1)
                };
                #[expect(clippy::expect_used, reason = "day 1 of next month is always valid")]
                NaiveDate::from_ymd_opt(y, m, 1).expect("first of next month")
            }
            Self::Year =>
            {
                #[expect(clippy::expect_used, reason = "Jan 1 of next year is always valid")]
                NaiveDate::from_ymd_opt(d.year() + 1, 1, 1).expect("first of next year")
            }
        };
        #[expect(clippy::expect_used, reason = "UTC midnight is always valid")]
        Utc.from_utc_datetime(&next_date.and_hms_opt(0, 0, 0).expect("midnight"))
    }

    /// Nominal interval span used for retention guards (24h, 7d, 31d, 366d).
    pub const fn span(self) -> Duration {
        match self {
            Self::Day => Duration::from_secs(24 * 3600),
            Self::Week => Duration::from_secs(7 * 24 * 3600),
            Self::Month => Duration::from_secs(31 * 24 * 3600),
            Self::Year => Duration::from_secs(366 * 24 * 3600),
        }
    }
}

impl Display for Interval {
    fn fmt(&self, f: &mut Formatter<'_>) -> FmtResult {
        f.write_str(self.as_str())
    }
}

/// Partition key declaration (`ID`, `TIMESTAMPTZ` column, or `DATE` column).
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum PartitionKey {
    /// Partitioned on a prefixed TSID column (`<prefix>_<13-char TSID>`, `COLLATE "C"`).
    ById {
        /// Column name (usually `"id"`).
        column: String,
        /// Entity prefix (for example `"rdg"`).
        prefix: String,
    },
    /// Partitioned on a `timestamptz` column.
    ByColumn {
        /// Column name.
        column: String,
    },
    /// Partitioned on a `date` column.
    ByDateColumn {
        /// Column name.
        column: String,
    },
}

impl PartitionKey {
    /// Partitioned on `"id"` with entity `prefix`.
    pub fn by_id(prefix: impl Into<String>) -> Self {
        Self::ById {
            column: "id".to_owned(),
            prefix: prefix.into(),
        }
    }

    /// Partitioned on a custom TSID column with entity `prefix`.
    pub fn by_id_column(column: impl Into<String>, prefix: impl Into<String>) -> Self {
        Self::ById {
            column: column.into(),
            prefix: prefix.into(),
        }
    }

    /// Partitioned on a `timestamptz` column.
    pub fn by_column(column: impl Into<String>) -> Self {
        Self::ByColumn {
            column: column.into(),
        }
    }

    /// Partitioned on a `date` column.
    pub fn by_date_column(column: impl Into<String>) -> Self {
        Self::ByDateColumn {
            column: column.into(),
        }
    }

    /// Column name.
    pub fn column(&self) -> &str {
        match self {
            Self::ById { column, .. }
            | Self::ByColumn { column }
            | Self::ByDateColumn { column } => column,
        }
    }

    /// Status kind (`"ID"` or `"COLUMN"`).
    pub const fn kind_str(&self) -> &'static str {
        match self {
            Self::ById { .. } => "ID",
            Self::ByColumn { .. } | Self::ByDateColumn { .. } => "COLUMN",
        }
    }

    /// Column type for `"COLUMN"` keys (`Some("TIMESTAMPTZ")`, `Some("DATE")`, or `None` for `"ID"`).
    pub const fn column_type_str(&self) -> Option<&'static str> {
        match self {
            Self::ById { .. } => None,
            Self::ByColumn { .. } => Some("TIMESTAMPTZ"),
            Self::ByDateColumn { .. } => Some("DATE"),
        }
    }

    /// Formats the SQL literal used inside `FOR VALUES FROM ('...') TO ('...')`.
    pub fn bound(&self, t: DateTime<Utc>) -> String {
        match self {
            Self::ById { prefix, .. } => id_bound(prefix, t),
            Self::ByColumn { .. } => t.format("%Y-%m-%d %H:%M:%S+00").to_string(),
            Self::ByDateColumn { .. } => t.format("%Y-%m-%d").to_string(),
        }
    }
}

/// Computes the TSID partition bound literal for instant `t`: `<prefix>_<TSID(ms << 22)>`.
///
/// Instants before the Unix epoch are clamped to `1970-01-01T00:00:00Z`.
pub fn id_bound(prefix: &str, t: DateTime<Utc>) -> String {
    let ms = t.timestamp_millis().max(0) as u64;
    format!("{prefix}_{}", tsid::encode(ms << TSID_INSTANT_SHIFT))
}

/// Returns `(lower_inclusive, upper_exclusive)` TSID bounds for a time window query
/// `WHERE id >= $lo AND id < $hi`.
pub fn id_range(prefix: &str, from: DateTime<Utc>, to: DateTime<Utc>) -> (String, String) {
    (id_bound(prefix, from), id_bound(prefix, to))
}

/// Returns the partition name `<table>_p<YYYYMMDD>` for an interval starting at `start`.
pub fn partition_name(table: &str, start: DateTime<Utc>) -> String {
    format!("{table}_p{}", start.format("%Y%m%d"))
}

fn suffix_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        #[expect(clippy::expect_used, reason = "static regex is valid")]
        Regex::new(r"^_p(\d{8})$").expect("valid suffix regex")
    })
}

/// Parses a framework-managed partition name for `table` and `interval`, returning its UTC
/// interval start if valid.
pub fn parse_partition_name(table: &str, interval: Interval, name: &str) -> Option<DateTime<Utc>> {
    if name.len() != table.len() + NAME_SUFFIX_LEN || !name.starts_with(table) {
        return None;
    }
    let caps = suffix_re().captures(&name[table.len()..])?;
    let date = NaiveDate::parse_from_str(caps.get(1)?.as_str(), "%Y%m%d").ok()?;
    let dt = Utc.from_utc_datetime(&date.and_hms_opt(0, 0, 0)?);
    if interval.start(dt) == dt {
        Some(dt)
    } else {
        None
    }
}

/// Computes the signed 64-bit PostgreSQL advisory lock key for `schema.table`:
/// FNV-1a 64-bit hash of UTF-8 bytes of `"fw-partitions:<schema>.<table>"`.
pub fn lock_key(schema: &str, table: &str) -> i64 {
    const FNV_OFFSET: u64 = 14_695_981_039_346_656_037;
    const FNV_PRIME: u64 = 1_099_511_628_211;
    let input = format!("{ADVISORY_KEY_SALT}{schema}.{table}");
    let mut hash = FNV_OFFSET;
    for byte in input.as_bytes() {
        hash ^= u64::from(*byte);
        hash = hash.wrapping_mul(FNV_PRIME);
    }
    hash as i64
}
