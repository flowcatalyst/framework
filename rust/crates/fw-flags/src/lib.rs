//! Feature flags (`BOOL` and closed `ENUM` only, `docs/contracts/flags.md`).

mod eval;
mod flag;
mod store;

pub use eval::{
    Clause, ClauseOp, ClientOverride, EvalContext, EvalReason, EvalResult, FlagState,
    IndexedSnapshot, Rollout, Rule, Snapshot, evaluate_state, rollout_bucket,
};
pub use flag::{
    FlagDefinition, FlagError, FlagValue, Governance, Lifecycle, MAX_DESCRIPTION_LENGTH, MODULE_ID,
    ValueType, is_valid_enum_value, is_valid_key,
};
#[cfg(feature = "postgres")]
pub use store::PostgresFlagStore;
#[cfg(feature = "redis")]
pub use store::RedisFlagStore;
pub use store::{FlagStore, Flags, MemoryFlagStore};
