//! Real-time SSE push hub, Ed25519 push tickets, declarative topic rules, replay, and
//! Memory / PostgreSQL (A1) / Redis Streams (A2) log drivers.

pub mod hub;
pub mod log;
pub mod tickets;
pub mod topic;
pub mod wire;

pub use hub::{PushHub, SubscribeRequest, SubscribeResponse};
#[cfg(feature = "redis")]
pub use log::RedisPushLog;
pub use log::{MemoryPushLog, PushEntry, PushLog, PushLogError, ReplayOutcome, replay_for};
#[cfg(feature = "postgres")]
pub use log::{PUSH_MODULE_ID, PostgresPushLog, migration_set};
pub use tickets::{
    CheckedTicket, Credentials, GrantDecision, Granter, MAX_TICKET_TOPICS, MAX_TICKET_TTL,
    MalformedTicket, TICKET_AUDIENCE, TICKET_TTL, TicketCheck, TicketClaims, TicketCnf, TicketKey,
    TicketKeys, TopicDenial, check_ticket,
};
pub use topic::{
    DEFAULT_MAX_DATA_BYTES, MAX_TOPIC_LENGTH, MAX_TYPE_LENGTH, PushValidationError, TopicPattern,
    TopicRule, encode_push_data, is_application, is_placeholder, is_segment, validate_topic,
    validate_type,
};
pub use wire::{
    HEARTBEAT_BYTES, STREAM_START_BYTES, format_auth_expired_event, format_push_event,
    format_reset_event, format_subscribed_event,
};
