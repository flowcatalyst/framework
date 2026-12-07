//! In-process SSE push hub and HTTP endpoints (`GET /push/keys`, `POST /push/subscriptions`, `GET /push/stream`).

use std::collections::HashMap;
use std::io::Error as IoError;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use axum::body::Body;
use base64::Engine;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use bytes::Bytes;
use fw_core::Clock;
use fw_http::{HttpError, Request, RouteOptions, Router};
use http::{HeaderValue, Method, Response, StatusCode, header};
use jiff::{SignedDuration, Timestamp};
use rand::RngCore;
use serde::{Deserialize, Serialize};
use tokio::sync::{broadcast, mpsc};
use tokio::time::interval;
use tokio_stream::StreamExt;
use tokio_stream::wrappers::{BroadcastStream, ReceiverStream};

use crate::log::{PushEntry, PushLog, ReplayOutcome, replay_for};
use crate::tickets::{Credentials, Granter, TopicDenial};
use crate::topic::{
    DEFAULT_MAX_DATA_BYTES, PushValidationError, encode_push_data, validate_topic, validate_type,
};
use crate::wire::{
    HEARTBEAT_BYTES, STREAM_START_BYTES, format_auth_expired_event, format_push_event,
    format_reset_event, format_subscribed_event,
};

const SUBSCRIPTION_TOKEN_TTL_SECS: i64 = 60;

/// Request body of `POST /push/subscriptions`.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SubscribeRequest {
    /// Concrete topics requested.
    pub topics: Vec<String>,
    /// Optional Ed25519 push tickets.
    #[serde(default)]
    pub tickets: Vec<String>,
    /// Optional explicit client identifier.
    #[serde(default)]
    pub client: Option<String>,
}

/// Response body of `POST /push/subscriptions`.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SubscribeResponse {
    /// One-time opaque stream token (`GET /push/stream?token=...`).
    pub token: String,
    /// Stream URL path.
    pub stream_url: String,
    /// Granted topics.
    pub granted: Vec<String>,
    /// Denied topics with codes.
    pub denied: Vec<TopicDenial>,
    /// Stream expiration timestamp.
    #[serde(with = "fw_core::instant_serde")]
    pub expires_at: Timestamp,
}

#[derive(Clone)]
struct PendingSubscription {
    client: String,
    topics: Vec<String>,
    expires_at: Timestamp,
    token_expires_at: Timestamp,
}

/// Real-time push hub combining durable log replay with live SSE fan-out.
pub struct PushHub {
    granter: Arc<Granter>,
    log: Arc<dyn PushLog>,
    clock: Arc<dyn Clock>,
    max_data_bytes: usize,
    heartbeat: Duration,
    tx: broadcast::Sender<PushEntry>,
    pending: Mutex<HashMap<String, PendingSubscription>>,
}

impl PushHub {
    /// Creates a [`PushHub`] backed by `granter` and `log`.
    #[must_use]
    pub fn new(granter: Arc<Granter>, log: Arc<dyn PushLog>, clock: Arc<dyn Clock>) -> Self {
        let (tx, _) = broadcast::channel(1024);
        Self {
            granter,
            log,
            clock,
            max_data_bytes: DEFAULT_MAX_DATA_BYTES,
            heartbeat: Duration::from_secs(15),
            tx,
            pending: Mutex::new(HashMap::new()),
        }
    }

    /// Configures maximum push data payload size (`push.max-data-bytes`).
    #[must_use]
    pub const fn with_max_data_bytes(mut self, max_bytes: usize) -> Self {
        self.max_data_bytes = max_bytes;
        self
    }

    /// Configures SSE heartbeat interval.
    #[must_use]
    pub const fn with_heartbeat(mut self, heartbeat: Duration) -> Self {
        self.heartbeat = heartbeat;
        self
    }

    /// Validates, appends to the durable log, and broadcasts a live push.
    ///
    /// # Errors
    ///
    /// Returns [`PushValidationError`] on invalid topic/type/data, or a string on log failure.
    pub async fn publish(
        &self,
        topic: &str,
        event_type: &str,
        client: Option<&str>,
        raw_json: &str,
    ) -> Result<PushEntry, String> {
        validate_topic(topic).map_err(|e: PushValidationError| e.to_string())?;
        validate_type(event_type).map_err(|e: PushValidationError| e.to_string())?;
        let compact = encode_push_data(raw_json, self.max_data_bytes)
            .map_err(|e: PushValidationError| e.to_string())?;
        let entry = self
            .log
            .append(
                topic.to_owned(),
                event_type.to_owned(),
                client.map(ToOwned::to_owned),
                compact,
                self.clock.now(),
            )
            .await
            .map_err(|e| e.to_string())?;
        drop(self.tx.send(entry.clone()));
        Ok(entry)
    }

    /// Subscribes directly to the in-process broadcast stream (for `fw-ui` `PushLive` bridge).
    #[must_use]
    pub fn subscribe_live(&self) -> broadcast::Receiver<PushEntry> {
        self.tx.subscribe()
    }

    /// Mounts `GET /push/keys`, `POST /push/subscriptions`, and `GET /push/stream` on `router`.
    pub fn mount(self: &Arc<Self>, router: &mut Router) {
        let opts = RouteOptions {
            registrant: "push".to_owned(),
            ..RouteOptions::default()
        };

        let hub = Arc::clone(self);
        router.route(
            Method::GET,
            "/push/keys",
            Arc::new(move |_req| {
                let hub = Arc::clone(&hub);
                Box::pin(async move { Ok(hub.handle_keys()) })
            }),
            opts.clone(),
        );

        let hub = Arc::clone(self);
        router.route(
            Method::POST,
            "/push/subscriptions",
            Arc::new(move |req| {
                let hub = Arc::clone(&hub);
                Box::pin(async move { hub.handle_subscribe(&req) })
            }),
            opts.clone(),
        );

        let hub = Arc::clone(self);
        router.route(
            Method::GET,
            "/push/stream",
            Arc::new(move |req| {
                let hub = Arc::clone(&hub);
                Box::pin(async move { hub.handle_stream(&req).await })
            }),
            opts,
        );
    }

    /// Handles `GET /push/keys`.
    #[must_use]
    pub fn handle_keys(&self) -> Response<Body> {
        let bytes = serde_json::to_vec(&self.granter.jwks_value()).unwrap_or_default();
        let mut resp = Response::new(Body::from(bytes));
        resp.headers_mut().insert(
            header::CONTENT_TYPE,
            HeaderValue::from_static("application/json"),
        );
        resp.headers_mut().insert(
            header::CACHE_CONTROL,
            HeaderValue::from_static("public, max-age=300"),
        );
        resp
    }

    /// Handles `POST /push/subscriptions`.
    ///
    /// # Errors
    ///
    /// Returns [`HttpError`] for validation, authentication, or authorization failure.
    pub fn handle_subscribe(&self, req: &Request) -> Result<Response<Body>, HttpError> {
        let body: SubscribeRequest = serde_json::from_slice(&req.body)
            .map_err(|e| HttpError::validation(format!("invalid subscribe body: {e}")))?;
        if body.topics.is_empty() {
            return Err(HttpError::validation("topics must not be empty"));
        }
        let mut deduped = Vec::with_capacity(body.topics.len());
        for t in &body.topics {
            validate_topic(t).map_err(|e| HttpError::new(400, e.code, e.message))?;
            if !deduped.iter().any(|existing| existing == t) {
                deduped.push(t.clone());
            }
        }
        let creds = req.context().map(|ctx| Credentials {
            context: ctx.clone(),
            proof_key: None,
            expires_at: None,
        });
        let now = self.clock.now();
        let decision = self
            .granter
            .decide(
                &deduped,
                &body.tickets,
                creds.as_ref(),
                body.client.as_deref(),
                now,
            )
            .map_err(|(err, _, _)| err)?;

        let mut token_bytes = [0_u8; 32];
        rand::rng().fill_bytes(&mut token_bytes);
        let token = URL_SAFE_NO_PAD.encode(token_bytes);
        let sub = PendingSubscription {
            client: decision.client,
            topics: decision.granted.clone(),
            expires_at: decision.expires_at,
            token_expires_at: now + SignedDuration::from_secs(SUBSCRIPTION_TOKEN_TTL_SECS),
        };
        if let Ok(mut map) = self.pending.lock() {
            map.insert(token.clone(), sub);
        }
        let out = SubscribeResponse {
            stream_url: format!("/push/stream?token={token}"),
            token,
            granted: decision.granted,
            denied: decision.denied,
            expires_at: decision.expires_at,
        };
        let bytes = serde_json::to_vec(&out).map_err(|_| HttpError::internal())?;
        let mut resp = Response::new(Body::from(bytes));
        *resp.status_mut() = StatusCode::CREATED;
        resp.headers_mut().insert(
            header::CONTENT_TYPE,
            HeaderValue::from_static("application/json"),
        );
        resp.headers_mut()
            .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
        Ok(resp)
    }

    /// Handles `GET /push/stream?token=...`.
    ///
    /// # Errors
    ///
    /// Returns `401 UNAUTHENTICATED` when the stream token is missing, unknown, or expired.
    pub async fn handle_stream(&self, req: &Request) -> Result<Response<Body>, HttpError> {
        let token = req
            .query_pairs()
            .into_iter()
            .find(|(k, _)| k == "token")
            .map(|(_, v)| v)
            .ok_or_else(|| HttpError::unauthenticated("missing stream token"))?;

        let now = self.clock.now();
        let sub = self
            .pending
            .lock()
            .ok()
            .and_then(|mut map| map.remove(&token))
            .filter(|s| now < s.token_expires_at)
            .ok_or_else(|| HttpError::unauthenticated("invalid or expired stream token"))?;

        let last_event_id = req
            .headers
            .get("last-event-id")
            .and_then(|v| v.to_str().ok())
            .map(ToOwned::to_owned);

        let rx = self.tx.subscribe();
        let (_, latest) = self
            .log
            .bounds()
            .await
            .map_err(|_| HttpError::unavailable("push log unavailable", 2))?;
        let replay = replay_for(
            self.log.as_ref(),
            &sub.topics,
            &sub.client,
            last_event_id.as_deref(),
        )
        .await
        .map_err(|_| HttpError::unavailable("push log unavailable", 2))?;

        let mut initial_chunks: Vec<Bytes> = Vec::new();
        initial_chunks.push(Bytes::from_static(STREAM_START_BYTES));
        initial_chunks.push(Bytes::from(format_subscribed_event(&sub.topics, latest)));
        let mut last_sent = latest;
        match replay {
            ReplayOutcome::Events(events) => {
                for ev in events {
                    last_sent = last_sent.max(ev.id);
                    initial_chunks.push(Bytes::from(format_push_event(
                        ev.id,
                        &ev.event_type,
                        &ev.topic,
                        &ev.data,
                    )));
                }
            }
            ReplayOutcome::Reset { reason, latest: l } => {
                last_sent = last_sent.max(l);
                initial_chunks.push(Bytes::from(format_reset_event(reason, l)));
            }
        }

        let topics = sub.topics;
        let client = sub.client;
        let expires_at = sub.expires_at;
        let clock = Arc::clone(&self.clock);
        let hb_dur = self.heartbeat;

        let stream = async_stream_body(
            initial_chunks,
            rx,
            topics,
            client,
            last_sent,
            expires_at,
            clock,
            hb_dur,
        );

        let mut resp = Response::new(Body::from_stream(stream));
        resp.headers_mut().insert(
            header::CONTENT_TYPE,
            HeaderValue::from_static("text/event-stream"),
        );
        resp.headers_mut().insert(
            header::CACHE_CONTROL,
            HeaderValue::from_static("no-cache, no-store"),
        );
        resp.headers_mut()
            .insert("x-accel-buffering", HeaderValue::from_static("no"));
        Ok(resp)
    }
}

#[expect(clippy::too_many_arguments, reason = "internal SSE stream state")]
fn async_stream_body(
    initial: Vec<Bytes>,
    rx: broadcast::Receiver<PushEntry>,
    topics: Vec<String>,
    client: String,
    mut last_sent: u64,
    expires_at: Timestamp,
    clock: Arc<dyn Clock>,
    hb_dur: Duration,
) -> impl futures::Stream<Item = Result<Bytes, IoError>> + Send + 'static {
    let (tx, rx_out) = mpsc::channel::<Result<Bytes, IoError>>(64);
    tokio::spawn(async move {
        for chunk in initial {
            if tx.send(Ok(chunk)).await.is_err() {
                return;
            }
        }
        let mut live = BroadcastStream::new(rx);
        let mut hb = interval(hb_dur);
        let _ = hb.tick().await;
        loop {
            if clock.now() >= expires_at {
                drop(tx.send(Ok(Bytes::from(format_auth_expired_event()))).await);
                return;
            }
            tokio::select! {
                maybe = live.next() => {
                    match maybe {
                        Some(Ok(ev)) => {
                            if ev.id > last_sent
                                && topics.iter().any(|t| t == &ev.topic)
                                && ev.visible_to(&client)
                            {
                                last_sent = ev.id;
                                let frame = format_push_event(ev.id, &ev.event_type, &ev.topic, &ev.data);
                                if tx.send(Ok(Bytes::from(frame))).await.is_err() {
                                    return;
                                }
                            }
                        }
                        Some(Err(_)) => {
                            // Lagged receiver: close so client reconnects with Last-Event-ID.
                            return;
                        }
                        None => return,
                    }
                }
                _ = hb.tick() => {
                    if tx.send(Ok(Bytes::from_static(HEARTBEAT_BYTES))).await.is_err() {
                        return;
                    }
                }
            }
        }
    });
    ReceiverStream::new(rx_out)
}
