//! Plans: what an attempt writes (write-path contract section 3).

use std::fmt;

use fw_core::{BoxFuture, ClientId};
use fw_db::{DbError, Tx};

use crate::aggregate::{Aggregate, Loaded, Version, VersionCheck, Write};
use crate::dispatch::DispatchJob;
use crate::event::{DomainEvent, ErasedEvent};
use crate::push::Push;
use crate::repository::Repository;

/// Writes an append-only row (an activity entry, a log line, a projection) inside a plan's
/// transaction. Never version-checked and never the audit subject.
pub trait Appender<R>: Send + Sync {
    /// Inserts `row` inside `tx`.
    fn append<'a>(&'a self, tx: &'a mut Tx, row: &'a R) -> BoxFuture<'a, Result<(), DbError>>;
}

/// What applying one write gave.
pub(crate) enum Applied {
    Done,
    /// Row count 0: someone else committed a change since the aggregate was loaded.
    Stale,
    /// Row count above 1: a bug in the repository.
    TooMany(u64),
}

/// One planned write, its type erased.
pub(crate) trait Persist: Send + Sync {
    /// `Some((client, entity_type, entity_id))` for an aggregate step; `None` for an append-only step.
    fn aggregate(&self) -> Option<(&ClientId, &'static str, &str)>;
    fn apply<'t>(&'t self, tx: &'t mut Tx) -> BoxFuture<'t, Result<Applied, DbError>>;
}

fn next(v: Version) -> VersionCheck {
    VersionCheck {
        expected: v,
        next: Version::stored(v.get().saturating_add(1)).unwrap_or(v),
    }
}

fn count(rows: u64) -> Applied {
    match rows {
        0 => Applied::Stale,
        1 => Applied::Done,
        n => Applied::TooMany(n),
    }
}

struct Save<'a, A, R> {
    write: Write<A>,
    repo: &'a R,
}

impl<A: Aggregate, R: Repository<A>> Persist for Save<'_, A, R> {
    fn aggregate(&self) -> Option<(&ClientId, &'static str, &str)> {
        let (client, a) = match &self.write {
            Write::Insert(f) => (&f.client, &f.value),
            Write::Update(l) => (&l.client, &l.value),
        };
        Some((client, A::entity_type(), a.id().as_ref()))
    }

    fn apply<'t>(&'t self, tx: &'t mut Tx) -> BoxFuture<'t, Result<Applied, DbError>> {
        Box::pin(async move {
            match &self.write {
                Write::Insert(f) => {
                    self.repo.insert(tx, &f.client, &f.value).await?;
                    Ok(Applied::Done)
                }
                Write::Update(l) => Ok(count(
                    self.repo
                        .update(tx, &l.client, &l.value, next(l.version))
                        .await?,
                )),
            }
        })
    }
}

struct Delete<'a, A, R> {
    loaded: Loaded<A>,
    repo: &'a R,
}

impl<A: Aggregate, R: Repository<A>> Persist for Delete<'_, A, R> {
    fn aggregate(&self) -> Option<(&ClientId, &'static str, &str)> {
        Some((
            &self.loaded.client,
            A::entity_type(),
            self.loaded.value.id().as_ref(),
        ))
    }

    fn apply<'t>(&'t self, tx: &'t mut Tx) -> BoxFuture<'t, Result<Applied, DbError>> {
        Box::pin(async move {
            let l = &self.loaded;
            Ok(count(
                self.repo
                    .delete(tx, &l.client, &l.value, next(l.version))
                    .await?,
            ))
        })
    }
}

struct Append<'a, R, A> {
    row: R,
    appender: &'a A,
}

impl<R: Send + Sync, A: Appender<R>> Persist for Append<'_, R, A> {
    fn aggregate(&self) -> Option<(&ClientId, &'static str, &str)> {
        None
    }

    fn apply<'t>(&'t self, tx: &'t mut Tx) -> BoxFuture<'t, Result<Applied, DbError>> {
        Box::pin(async move {
            self.appender.append(tx, &self.row).await?;
            Ok(Applied::Done)
        })
    }
}

pub(crate) enum StepEvent<'a> {
    /// The plan's result event.
    Result,
    Other(Box<dyn ErasedEvent + 'a>),
    None,
}

pub(crate) struct Step<'a> {
    pub(crate) write: Option<Box<dyn Persist + 'a>>,
    pub(crate) event: StepEvent<'a>,
}

/// What a use case's `execute` decided to write: aggregates/appends in order, events, dispatch
/// jobs, and pushes — or an idempotent [`Plan::no_change`] with nothing written.
pub struct Plan<'a, E> {
    pub(crate) result: Option<E>,
    pub(crate) no_change_reason: Option<String>,
    pub(crate) steps: Vec<Step<'a>>,
    pub(crate) jobs: Vec<DispatchJob>,
    pub(crate) pushes: Vec<Push>,
}

impl<E: fmt::Debug> fmt::Debug for Plan<'_, E> {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Plan")
            .field("result", &self.result)
            .field("no_change_reason", &self.no_change_reason)
            .field("steps", &self.steps.len())
            .field("jobs", &self.jobs.len())
            .field("pushes", &self.pushes.len())
            .finish()
    }
}

impl<'a, E: DomainEvent + 'a> Plan<'a, E> {
    /// An idempotent no-op: nothing is written, no transaction is opened, and metrics record
    /// `outcome="no_change"`.
    #[must_use]
    pub fn no_change() -> Self {
        Self {
            result: None,
            no_change_reason: None,
            steps: Vec::new(),
            jobs: Vec::new(),
            pushes: Vec::new(),
        }
    }

    /// An idempotent no-op with a caller-visible reason.
    #[must_use]
    pub fn no_change_because(reason: impl Into<String>) -> Self {
        Self {
            result: None,
            no_change_reason: Some(reason.into()),
            steps: Vec::new(),
            jobs: Vec::new(),
            pushes: Vec::new(),
        }
    }

    /// Saves an aggregate (an insert for [`crate::Fresh`], an update for [`Loaded`]) with the
    /// result event.
    pub fn save<A, R>(write: impl Into<Write<A>>, repo: &'a R, event: E) -> Self
    where
        A: Aggregate + 'a,
        R: Repository<A>,
    {
        Self {
            result: Some(event),
            no_change_reason: None,
            steps: vec![Step {
                write: Some(Box::new(Save {
                    write: write.into(),
                    repo,
                })),
                event: StepEvent::Result,
            }],
            jobs: Vec::new(),
            pushes: Vec::new(),
        }
    }

    /// Deletes a loaded aggregate, with the result event.
    pub fn delete<A, R>(aggregate: Loaded<A>, repo: &'a R, event: E) -> Self
    where
        A: Aggregate + 'a,
        R: Repository<A>,
    {
        Self {
            result: Some(event),
            no_change_reason: None,
            steps: vec![Step {
                write: Some(Box::new(Delete {
                    loaded: aggregate,
                    repo,
                })),
                event: StepEvent::Result,
            }],
            jobs: Vec::new(),
            pushes: Vec::new(),
        }
    }

    /// Writes only the result event.
    pub fn emit(event: E) -> Self {
        Self {
            result: Some(event),
            no_change_reason: None,
            steps: vec![Step {
                write: None,
                event: StepEvent::Result,
            }],
            jobs: Vec::new(),
            pushes: Vec::new(),
        }
    }

    /// Saves another aggregate, with its event.
    #[must_use]
    pub fn and_save<A, R>(
        mut self,
        write: impl Into<Write<A>>,
        repo: &'a R,
        event: impl DomainEvent + 'a,
    ) -> Self
    where
        A: Aggregate + 'a,
        R: Repository<A>,
    {
        self.steps.push(Step {
            write: Some(Box::new(Save {
                write: write.into(),
                repo,
            })),
            event: StepEvent::Other(Box::new(event)),
        });
        self
    }

    /// Deletes another loaded aggregate, with its event.
    #[must_use]
    pub fn and_delete<A, R>(
        mut self,
        aggregate: Loaded<A>,
        repo: &'a R,
        event: impl DomainEvent + 'a,
    ) -> Self
    where
        A: Aggregate + 'a,
        R: Repository<A>,
    {
        self.steps.push(Step {
            write: Some(Box::new(Delete {
                loaded: aggregate,
                repo,
            })),
            event: StepEvent::Other(Box::new(event)),
        });
        self
    }

    /// Writes an append-only row in the plan's transaction (in plan order). Must accompany at
    /// least one aggregate step (otherwise the runner fails with `INTERNAL / APPEND_ONLY_PLAN`).
    #[must_use]
    pub fn and_append<R, A>(mut self, row: R, appender: &'a A) -> Self
    where
        R: Send + Sync + 'a,
        A: Appender<R>,
    {
        self.steps.push(Step {
            write: Some(Box::new(Append { row, appender })),
            event: StepEvent::None,
        });
        self
    }

    /// Writes another event.
    #[must_use]
    pub fn and_emit(mut self, event: impl DomainEvent + 'a) -> Self {
        self.steps.push(Step {
            write: None,
            event: StepEvent::Other(Box::new(event)),
        });
        self
    }

    /// Writes a dispatch job (after the events, before the audit row).
    #[must_use]
    pub fn and_dispatch(mut self, job: DispatchJob) -> Self {
        self.jobs.push(job);
        self
    }

    /// Writes a push message to clients in the same transaction.
    #[must_use]
    pub fn and_push(mut self, push: Push) -> Self {
        self.pushes.push(push);
        self
    }

    /// Whether this plan is an idempotent no-op.
    #[must_use]
    pub fn is_no_change(&self) -> bool {
        self.result.is_none()
    }

    /// The result event, when not a no-op.
    #[must_use]
    pub fn result(&self) -> Option<&E> {
        self.result.as_ref()
    }
}
