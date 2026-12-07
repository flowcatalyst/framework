//! Platform-mediated outbound transactional mail (`docs/contracts/mail.md`).
//!
//! Applications declare [`MailType`]s in code via [`MailModule`], build validated [`Mail`]
//! messages with [`Mail::builder`], and attach them to use-case plans via [`Mails::mail`] (or
//! send notifications outside use cases via [`Mails::send`] / [`Mails::send_alone`]). The
//! framework holds no SMTP/provider driver or credential: in `platform` mode it writes a `MAIL`
//! row to `outbox_messages` inside the business transaction, and in `log` mode (allowed only in
//! `APP_ENV=local|test`) it logs each message after commit.
//!
//! Platform delivery outcomes (`platform:mail:*`) are received on a dedicated named dispatch
//! endpoint via [`on_mail_outcomes`] and decoded into [`MailOutcome`].

mod message;
mod module;
mod outcomes;
pub mod testing;

pub use message::{
    Address, DEFAULT_REPEAT_WINDOW, InvalidMessageError, InvalidMessageReason, MAX_ADDRESS_LENGTH,
    MAX_BODY_BYTES, MAX_IDEMPOTENCY_KEY_BYTES, MAX_LOCAL_PART, MAX_NAME_LENGTH, MAX_RECIPIENTS,
    MAX_REFERENCE_CHARS, MAX_REPEAT_WINDOW, MAX_SUBJECT_LENGTH, Mail, MailBuilder, MailType, item,
};
pub use module::{
    MAIL_MODULE_ID, MailBuildOptions, MailDeclared, MailDriver, MailError, MailModule,
    MailTypeDefinition, MailTypeSyncRequest, Mails, check_mail_types_for_application,
    mail_type_sync_path, settings,
};
pub use outcomes::{
    MAIL_BOUNCED_EVENT, MAIL_COMPLAINED_EVENT, MAIL_DELIVERED_EVENT, MAIL_DROPPED_EVENT,
    MAIL_OUTCOME_EVENTS, MAIL_OUTCOME_PATTERN, MAIL_OUTCOMES_ENDPOINT, MAIL_SENT_EVENT,
    MAIL_TYPE_PAUSED_EVENT, MAIL_TYPE_RESUMED_EVENT, MailDeliveryOutcome, MailDropReason,
    MailOutcome, MailOutcomeHandler, MailOutcomeParseError, MailOutcomesSubscription,
    mail_outcomes_subscription, mail_outcomes_subscription_code, on_mail_outcomes,
};
