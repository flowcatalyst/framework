//! Definition sync (flowcatalyst contract section 2): sends a validated [`Catalog`] to the
//! platform, one request per category, and the `sync [--dry-run]` command a deploy runs.

use std::fmt;
use std::io::Write;
use std::process::ExitCode;
use std::sync::Arc;

use fw_core::{BoxFuture, Command};
use http::Method;
use serde_json::{Map, Value, json};

use crate::catalog::{Catalog, CatalogJob};
use crate::client::PlatformClient;
use crate::definitions::{
    ConnectionDef, DispatchPoolDef, DocDef, EventTypeDef, ProcessDef, RoleDef, SubscriptionDef,
};

/// Whether a sync sends anything.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SyncMode {
    /// Sends the definitions to the platform.
    Apply,
    /// Reports what would be sent; no request is made.
    DryRun,
}

/// A kind of definition, in the order the sync sends them: roles, event types, connections,
/// dispatch pools, subscriptions, processes, scheduled jobs and documentation (pools before
/// subscriptions, so a first deploy works).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Category {
    /// The application's roles, with the permissions they grant.
    Roles,
    /// The event types the application publishes.
    EventTypes,
    /// The application's connections.
    Connections,
    /// The dispatch pools.
    DispatchPools,
    /// The subscriptions.
    Subscriptions,
    /// The documented processes.
    Processes,
    /// The scheduled jobs.
    ScheduledJobs,
    /// The documentation pages.
    Docs,
}

impl Category {
    /// Every category, in sync order.
    pub const ALL: [Self; 8] = [
        Self::Roles,
        Self::EventTypes,
        Self::Connections,
        Self::DispatchPools,
        Self::Subscriptions,
        Self::Processes,
        Self::ScheduledJobs,
        Self::Docs,
    ];

    /// The category as reports spell it (`ROLES`, `EVENT_TYPES`, ...).
    #[must_use]
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Roles => "ROLES",
            Self::EventTypes => "EVENT_TYPES",
            Self::Connections => "CONNECTIONS",
            Self::DispatchPools => "DISPATCH_POOLS",
            Self::Subscriptions => "SUBSCRIPTIONS",
            Self::Processes => "PROCESSES",
            Self::ScheduledJobs => "SCHEDULED_JOBS",
            Self::Docs => "DOCS",
        }
    }

    /// The segment of `POST /api/applications/{app}/{resource}/sync`.
    const fn resource(self) -> &'static str {
        match self {
            Self::Roles => "roles",
            Self::EventTypes => "event-types",
            Self::Connections => "connections",
            Self::DispatchPools => "dispatch-pools",
            Self::Subscriptions => "subscriptions",
            Self::Processes => "processes",
            Self::ScheduledJobs => "scheduled-jobs",
            Self::Docs => "docs",
        }
    }
}

impl fmt::Display for Category {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

/// What happened to one category.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Outcome {
    /// The category was sent and accepted.
    Synced,
    /// A dry run would have sent it.
    WouldSync,
    /// There was nothing to send.
    Skipped,
    /// Sending it failed.
    Failed,
}

impl Outcome {
    /// The outcome as reports spell it (`SYNCED`, `WOULD_SYNC`, `SKIPPED`, `FAILED`).
    #[must_use]
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Synced => "SYNCED",
            Self::WouldSync => "WOULD_SYNC",
            Self::Skipped => "SKIPPED",
            Self::Failed => "FAILED",
        }
    }
}

impl fmt::Display for Outcome {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

/// The result for one category.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CategoryResult {
    /// The category.
    pub category: Category,
    /// What happened to it.
    pub outcome: Outcome,
    /// The number of definitions of the category.
    pub sent: usize,
    /// How many the platform created.
    pub created: u64,
    /// How many the platform updated.
    pub updated: u64,
    /// How many the platform deleted (archived, for scheduled jobs). The framework never asks
    /// for deletions, so this stays 0 unless the platform reports otherwise.
    pub deleted: u64,
    /// The codes: the ones the platform reports synced, or the ones a dry run would send.
    pub codes: Vec<String>,
    /// The failure's message; empty otherwise.
    pub message: String,
}

impl CategoryResult {
    fn skipped(category: Category) -> Self {
        Self {
            category,
            outcome: Outcome::Skipped,
            sent: 0,
            created: 0,
            updated: 0,
            deleted: 0,
            codes: Vec::new(),
            message: String::new(),
        }
    }

    /// The line `sync` prints: the category and outcome padded to 15 and 10 columns, then the
    /// counts (synced), the codes a dry run would send, and the message.
    #[must_use]
    pub fn describe(&self) -> String {
        let mut line = format!(
            "{:<15} {:<10}",
            self.category.as_str(),
            self.outcome.as_str()
        );
        match self.outcome {
            Outcome::Synced => {
                line.push_str(&format!(
                    " sent={} created={} updated={} deleted={}",
                    self.sent, self.created, self.updated, self.deleted
                ));
            }
            Outcome::WouldSync => {
                line.push_str(&format!(
                    " would send {}: {}",
                    self.sent,
                    self.codes.join(", ")
                ));
            }
            Outcome::Skipped | Outcome::Failed => {}
        }
        if !self.message.is_empty() {
            line.push_str(" - ");
            line.push_str(&self.message);
        }
        line.trim_end().to_owned()
    }
}

/// The result of a sync: one result per category, in sync order.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SyncReport {
    /// The mode the sync ran in.
    pub mode: SyncMode,
    /// One result per category, in sync order.
    pub categories: Vec<CategoryResult>,
}

impl SyncReport {
    /// The result of a category.
    #[must_use]
    pub fn of(&self, category: Category) -> Option<&CategoryResult> {
        self.categories.iter().find(|c| c.category == category)
    }

    /// Whether any category failed.
    #[must_use]
    pub fn has_failures(&self) -> bool {
        self.categories.iter().any(|c| c.outcome == Outcome::Failed)
    }

    /// The report's lines, one per category.
    #[must_use]
    pub fn describe(&self) -> Vec<String> {
        self.categories
            .iter()
            .map(CategoryResult::describe)
            .collect()
    }
}

/// Why a sync did not succeed.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
pub enum SyncError {
    /// `flowcatalyst.enabled` is false: nothing was sent.
    #[error("flowcatalyst is disabled (flowcatalyst.enabled=false); nothing to sync")]
    Disabled,
    /// At least one category failed, after all of them were attempted. The report says which.
    #[error("definition sync failed: {}", failed_categories(.0))]
    Failed(SyncReport),
}

fn failed_categories(report: &SyncReport) -> String {
    report
        .categories
        .iter()
        .filter(|c| c.outcome == Outcome::Failed)
        .map(|c| format!("{} ({})", c.category, c.message))
        .collect::<Vec<_>>()
        .join("; ")
}

/// Sends the catalog to the platform (flowcatalyst contract section 2): one request per
/// category, in the order of [`Category::ALL`], so one category's failure does not stop the
/// others. A category with nothing declared is skipped. A dry run reports what would be sent
/// and makes no request.
///
/// The sync is idempotent. Removing a definition from code does not delete it on the platform:
/// the framework never asks the platform to remove what is not listed (deletions are an
/// operator's act). Permissions travel only inside roles; a declared permission no role grants
/// is logged as a warning.
///
/// # Errors
///
/// [`SyncError::Disabled`] when the platform client is disabled, and [`SyncError::Failed`] with
/// the whole report when any category failed.
pub async fn sync(
    client: &PlatformClient,
    catalog: &Catalog,
    mode: SyncMode,
) -> Result<SyncReport, SyncError> {
    if !client.enabled() {
        return Err(SyncError::Disabled);
    }
    for code in catalog.permissions_without_role() {
        tracing::warn!(
            permission = code,
            "sync: a permission is declared but no role grants it; permissions reach the platform only through roles, so it is not sent"
        );
    }
    let mut report = SyncReport {
        mode,
        categories: Vec::with_capacity(Category::ALL.len()),
    };
    for category in Category::ALL {
        let codes = declared_codes(catalog, category);
        let result = if codes.is_empty() {
            CategoryResult::skipped(category)
        } else if mode == SyncMode::DryRun {
            CategoryResult {
                outcome: Outcome::WouldSync,
                sent: codes.len(),
                codes,
                ..CategoryResult::skipped(category)
            }
        } else {
            send(client, catalog, category, codes.len()).await
        };
        tracing::info!(category = category.as_str(), "sync {}", result.describe());
        report.categories.push(result);
    }
    if report.has_failures() {
        Err(SyncError::Failed(report))
    } else {
        Ok(report)
    }
}

fn declared_codes(catalog: &Catalog, category: Category) -> Vec<String> {
    match category {
        Category::Roles => catalog.roles().iter().map(|r| r.name.clone()).collect(),
        Category::EventTypes => catalog
            .event_types()
            .iter()
            .map(|e| e.code.clone())
            .collect(),
        Category::Connections => catalog
            .connections()
            .iter()
            .map(|c| c.code.clone())
            .collect(),
        Category::DispatchPools => catalog
            .dispatch_pools()
            .iter()
            .map(|p| p.code.clone())
            .collect(),
        Category::Subscriptions => catalog
            .subscriptions()
            .iter()
            .map(|s| s.code.clone())
            .collect(),
        Category::Processes => catalog.processes().iter().map(|p| p.code.clone()).collect(),
        Category::ScheduledJobs => catalog
            .scheduled_jobs()
            .iter()
            .map(|j| j.job.code.clone())
            .collect(),
        Category::Docs => catalog.docs().iter().map(|d| d.slug.clone()).collect(),
    }
}

/// The request body of a category (the platform's per-resource sync shapes, as the SDKs send
/// them: an empty optional field is left out).
fn body(catalog: &Catalog, category: Category) -> Value {
    match category {
        Category::Roles => json!({ "roles": list(catalog.roles(), role_item) }),
        Category::EventTypes => {
            json!({ "eventTypes": list(catalog.event_types(), event_type_item) })
        }
        Category::Connections => {
            json!({ "connections": list(catalog.connections(), connection_item) })
        }
        Category::DispatchPools => json!({ "pools": list(catalog.dispatch_pools(), pool_item) }),
        Category::Subscriptions => {
            json!({ "subscriptions": list(catalog.subscriptions(), subscription_item) })
        }
        Category::Processes => json!({ "processes": list(catalog.processes(), process_item) }),
        Category::ScheduledJobs => json!({ "jobs": list(catalog.scheduled_jobs(), job_item) }),
        Category::Docs => json!({ "docs": list(catalog.docs(), doc_item) }),
    }
}

fn list<T>(items: &[T], item: fn(&T) -> Value) -> Value {
    Value::Array(items.iter().map(item).collect())
}

fn put_text(map: &mut Map<String, Value>, key: &str, value: &str) {
    if !value.is_empty() {
        map.insert(key.to_owned(), Value::String(value.to_owned()));
    }
}

fn put_positive(map: &mut Map<String, Value>, key: &str, value: u32) {
    if value > 0 {
        map.insert(key.to_owned(), Value::from(value));
    }
}

fn put_true(map: &mut Map<String, Value>, key: &str, value: bool) {
    if value {
        map.insert(key.to_owned(), Value::Bool(true));
    }
}

fn named(code_key: &str, code: &str, name: &str, description: &str) -> Map<String, Value> {
    let mut map = Map::new();
    map.insert(code_key.to_owned(), Value::String(code.to_owned()));
    map.insert("name".to_owned(), Value::String(name.to_owned()));
    put_text(&mut map, "description", description);
    map
}

/// A role: `clientManaged` is sent only for a marked role; the platform stores a missing flag
/// as false.
fn role_item(r: &RoleDef) -> Value {
    let mut map = Map::new();
    map.insert("name".to_owned(), Value::String(r.name.clone()));
    put_text(&mut map, "displayName", &r.display_name);
    put_text(
        &mut map,
        "description",
        r.description.as_deref().unwrap_or(""),
    );
    if !r.permissions.is_empty() {
        map.insert("permissions".to_owned(), json!(r.permissions));
    }
    put_true(&mut map, "clientManaged", r.client_managed);
    Value::Object(map)
}

fn event_type_item(e: &EventTypeDef) -> Value {
    Value::Object(named("code", &e.code, &e.name, &e.description))
}

fn connection_item(c: &ConnectionDef) -> Value {
    Value::Object(named("code", &c.code, &c.name, &c.description))
}

fn pool_item(p: &DispatchPoolDef) -> Value {
    let mut map = named("code", &p.code, &p.name, &p.description);
    put_positive(&mut map, "concurrency", p.concurrency);
    put_positive(&mut map, "rateLimit", p.rate_limit);
    Value::Object(map)
}

fn subscription_item(s: &SubscriptionDef) -> Value {
    let mut map = named("code", &s.code, &s.name, &s.description);
    map.insert("target".to_owned(), Value::String(s.target.clone()));
    put_text(&mut map, "connectionCode", &s.connection_code);
    put_true(&mut map, "sharedConnection", s.shared_connection);
    let bindings: Vec<Value> = s
        .event_types
        .iter()
        .map(|code| json!({ "eventTypeCode": code }))
        .collect();
    map.insert("eventTypes".to_owned(), Value::Array(bindings));
    put_text(&mut map, "dispatchPoolCode", &s.dispatch_pool_code);
    if let Some(mode) = s.mode {
        map.insert("mode".to_owned(), Value::String(mode.as_str().to_owned()));
    }
    put_positive(&mut map, "maxRetries", s.max_retries);
    put_positive(&mut map, "timeoutSeconds", s.timeout_seconds);
    put_true(&mut map, "dataOnly", s.data_only);
    Value::Object(map)
}

fn process_item(p: &ProcessDef) -> Value {
    let mut map = named("code", &p.code, &p.name, &p.description);
    put_text(&mut map, "body", &p.body);
    put_text(&mut map, "diagramType", &p.diagram_type);
    if !p.tags.is_empty() {
        map.insert("tags".to_owned(), json!(p.tags));
    }
    Value::Object(map)
}

fn job_item(j: &CatalogJob) -> Value {
    let job = &j.job;
    let mut map = named("code", &job.code, &job.name, &job.description);
    map.insert("crons".to_owned(), json!(job.crons()));
    put_text(&mut map, "timezone", &job.timezone);
    if let Some(payload) = &job.payload {
        map.insert("payload".to_owned(), payload.clone());
    }
    put_true(&mut map, "concurrent", job.concurrent);
    put_true(&mut map, "tracksCompletion", job.tracks_completion);
    put_positive(&mut map, "timeoutSeconds", job.timeout_seconds);
    put_positive(&mut map, "deliveryMaxAttempts", job.delivery_max_attempts);
    put_text(&mut map, "targetUrl", j.target_url.as_deref().unwrap_or(""));
    Value::Object(map)
}

fn doc_item(d: &DocDef) -> Value {
    let mut map = Map::new();
    map.insert("slug".to_owned(), Value::String(d.slug.clone()));
    put_text(&mut map, "title", &d.title);
    map.insert("content".to_owned(), Value::String(d.content.clone()));
    Value::Object(map)
}

async fn send(
    client: &PlatformClient,
    catalog: &Catalog,
    category: Category,
    sent: usize,
) -> CategoryResult {
    let path = format!(
        "/api/applications/{}/{}/sync",
        client.application().as_str(),
        category.resource()
    );
    let request = body(catalog, category);
    let mut result = CategoryResult {
        sent,
        ..CategoryResult::skipped(category)
    };
    match client
        .exchange(Method::POST, &path, &[], Some(&request), true)
        .await
    {
        Ok(answer) => {
            result.outcome = Outcome::Synced;
            if category == Category::ScheduledJobs {
                // The scheduled-job sync answers per-code lists, not counts.
                let created = text_list(&answer, "created");
                let updated = text_list(&answer, "updated");
                result.created = created.len() as u64;
                result.updated = updated.len() as u64;
                result.deleted = text_list(&answer, "archived").len() as u64;
                result.codes = created.into_iter().chain(updated).collect();
            } else {
                result.created = count(&answer, "created");
                result.updated = count(&answer, "updated");
                result.deleted = count(&answer, "deleted");
                result.codes = text_list(&answer, "syncedCodes");
            }
        }
        Err(err) => {
            result.outcome = Outcome::Failed;
            result.message = err.to_string();
        }
    }
    result
}

fn count(answer: &Value, key: &str) -> u64 {
    answer.get(key).and_then(Value::as_u64).unwrap_or(0)
}

fn text_list(answer: &Value, key: &str) -> Vec<String> {
    answer
        .get(key)
        .and_then(Value::as_array)
        .map(|items| {
            items
                .iter()
                .filter_map(Value::as_str)
                .map(ToOwned::to_owned)
                .collect()
        })
        .unwrap_or_default()
}

/// The `sync [--dry-run]` command (flowcatalyst contract section 2): an application registers
/// it with `boot.command(SyncCommand::new(platform, catalog))` and its deploy runs
/// `<binary> sync`. Exit codes: 0 success, 1 a category failed, 2 a bad argument or a disabled
/// module.
#[derive(Clone)]
pub struct SyncCommand {
    platform: Arc<PlatformClient>,
    catalog: Arc<Catalog>,
}

impl SyncCommand {
    /// The command for a platform client and the application's validated catalog.
    #[must_use]
    pub fn new(platform: Arc<PlatformClient>, catalog: Catalog) -> Self {
        Self {
            platform,
            catalog: Arc::new(catalog),
        }
    }
}

impl fmt::Debug for SyncCommand {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("SyncCommand")
            .field("application", &self.catalog.application().as_str())
            .finish_non_exhaustive()
    }
}

impl SyncCommand {
    /// Runs the command and returns its exit code: 0 success, 1 a category failed, 2 a bad
    /// argument or a disabled module. [`Command::run`] is this, as an [`ExitCode`].
    pub async fn execute(&self, args: &[String], out: &mut (dyn Write + Send)) -> u8 {
        let mut mode = SyncMode::Apply;
        for arg in args {
            if arg != "--dry-run" {
                writeln!(out, "unknown argument: {arg}").ok();
                writeln!(out, "usage: sync [--dry-run]").ok();
                return 2;
            }
            mode = SyncMode::DryRun;
        }
        let report = match sync(&self.platform, &self.catalog, mode).await {
            Ok(report) => report,
            Err(SyncError::Disabled) => {
                writeln!(out, "{}", SyncError::Disabled).ok();
                return 2;
            }
            Err(SyncError::Failed(report)) => {
                for line in report.describe() {
                    writeln!(out, "{line}").ok();
                }
                writeln!(out, "sync failed").ok();
                return 1;
            }
        };
        for line in report.describe() {
            writeln!(out, "{line}").ok();
        }
        match mode {
            SyncMode::DryRun => writeln!(out, "dry run: nothing was sent").ok(),
            SyncMode::Apply => writeln!(out, "sync complete").ok(),
        };
        0
    }
}

impl Command for SyncCommand {
    fn name(&self) -> &'static str {
        "sync"
    }

    fn run<'a>(
        &'a self,
        args: Vec<String>,
        out: &'a mut (dyn Write + Send),
    ) -> BoxFuture<'a, ExitCode> {
        Box::pin(async move { ExitCode::from(self.execute(&args, out).await) })
    }
}
