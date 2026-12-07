//! Contract, HTTP, UI, authorization, and OpenAPI tests for Sample Title (`sample-app`).
#![allow(clippy::unwrap_used, clippy::expect_used, clippy::panic)]

use std::fs;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use fw_admin::{AdminRegistry, AdminRuntime, register_config_section};
use fw_core::config::Environment;
use fw_core::health::Health;
use fw_core::{
    AppBuilder, AppName, ApplicationCode, Boot, ClientId, Clock, Context, FixedClock, Ids,
    Permission, PrincipalId, ServiceError,
};
use fw_flowcatalyst::check_client_managed_role_conflicts;
use fw_http::{DispatcherConfig, Request, Router, TestClient};
use fw_usecase::{ErrorKind, Events, UseCase};
use http::{HeaderValue, Method};
use jiff::Timestamp;
use serde_json::{Value, json};

use sample_app::app::{APPLICATION_CODE, build, build_views, declare, openapi_json, roles};
use sample_app::sample_items as domain;

fn build_test_client() -> TestClient {
    let app_code = ApplicationCode::try_from(APPLICATION_CODE).unwrap();
    let health = Arc::new(Health::new(Duration::from_secs(2), Vec::new(), Vec::new()));
    let runtime = AdminRuntime {
        application: app_code,
        framework: Some("flowcatalyst-rust".to_owned()),
        environment: "test".to_owned(),
        started_at: Timestamp::UNIX_EPOCH,
        health: Arc::clone(&health),
    };
    let admin = AdminRegistry::new(runtime, false);
    register_config_section(&admin, Arc::new(Vec::new()), true);
    admin.section(domain::admin_section(None));

    let views = build_views(true).unwrap();

    let mut router = Router::new();
    router.openapi_info(APPLICATION_CODE, "1");
    router.context_resolver(Arc::new(|req: &mut Request| {
        let auth_hdr = req
            .headers
            .get("x-test-perms")
            .and_then(|v| v.to_str().ok())
            .map(str::to_owned);
        Box::pin(async move {
            let Some(raw_perms) = auth_hdr else {
                return Err(fw_http::HttpError::unauthenticated("sign in required"));
            };
            let perms: Vec<Permission> = raw_perms
                .split(',')
                .filter(|s| !s.trim().is_empty())
                .map(|s| Permission::try_from(s.trim()).unwrap())
                .collect();
            Ok(Context::new(ClientId::new("acme").unwrap())
                .with_principal(PrincipalId::new("user-1").unwrap())
                .with_permissions(perms))
        })
    }));

    views.register_routes(&mut router);
    domain::mount_routes(&mut router, None, None, views);
    admin.mount(&mut router).unwrap();

    let dispatcher = router
        .build(DispatcherConfig {
            environment: "test".to_owned(),
            health: Some((*health).clone()),
            ..DispatcherConfig::default()
        })
        .unwrap();
    TestClient::new(dispatcher)
}

#[test]
fn committed_openapi_document_is_current() {
    let got = openapi_json().expect("emit OpenAPI document");
    let path = Path::new(env!("CARGO_MANIFEST_DIR")).join("web/openapi.json");
    if std::env::var("OPENAPI_UPDATE").as_deref() == Ok("1") {
        fs::write(&path, &got).expect("write web/openapi.json");
        return;
    }
    let want = fs::read_to_string(&path).expect("read web/openapi.json");
    assert_eq!(
        got, want,
        "web/openapi.json is out of date; run `make openapi` to regenerate"
    );
}

#[test]
fn domain_validation_and_authorization_rules() {
    let blank_err = domain::SampleItemTitle::parse("   ").unwrap_err();
    assert_eq!(blank_err.kind(), ErrorKind::Validation);
    let too_long = "x".repeat(201);
    let long_err = domain::SampleItemTitle::parse(&too_long).unwrap_err();
    assert_eq!(long_err.kind(), ErrorKind::Validation);
    let title = domain::SampleItemTitle::parse("  First record  ").unwrap();
    assert_eq!(title.as_str(), "First record");

    let clock = Arc::new(FixedClock::at(Timestamp::UNIX_EPOCH));
    let ids = Ids::seeded(clock.clone(), 1);
    let id = ids.next();
    let item = domain::SampleItem::open(id, title, clock.now());
    assert!(item.is_open());
    assert_eq!(item.status, domain::SampleItemStatus::Open);

    let closed = item.close(clock.now());
    assert!(!closed.is_open());
    assert_eq!(closed.status, domain::SampleItemStatus::Closed);

    // Authorization checks: unauthenticated -> PRINCIPAL_REQUIRED, missing permission -> FORBIDDEN.
    let anonymous = Context::new(ClientId::new("acme").unwrap());
    let err = domain::authorize_manage(&anonymous).unwrap_err();
    assert_eq!(err.kind(), ErrorKind::Authorization);
    assert_eq!(err.code(), "PRINCIPAL_REQUIRED");

    let reader = Context::new(ClientId::new("acme").unwrap())
        .with_principal(PrincipalId::new("user-1").unwrap())
        .with_permissions(vec![Permission::try_from(domain::READ_PERMISSION).unwrap()]);
    let err = domain::authorize_manage(&reader).unwrap_err();
    assert_eq!(err.kind(), ErrorKind::Authorization);
    assert_eq!(err.code(), "FORBIDDEN");

    let editor = Context::new(ClientId::new("acme").unwrap())
        .with_principal(PrincipalId::new("user-1").unwrap())
        .with_permissions(vec![
            Permission::try_from(domain::MANAGE_PERMISSION).unwrap(),
        ]);
    assert!(domain::authorize_manage(&editor).is_ok());

    // UseCase trait types wire cleanly with the clock, ids and events factory.
    let events = Events::new(clock.clone(), ids.clone());
    let cases = domain::SampleItemUseCases::new(ids, clock, events);
    assert_eq!(
        <domain::OpenSampleItemUseCase as UseCase>::NAME.as_str(),
        "open-sample-item"
    );
    assert_eq!(
        <domain::CloseSampleItemUseCase as UseCase>::NAME.as_str(),
        "close-sample-item"
    );
    let _cmd = domain::OpenSampleItem::parse("Valid title").unwrap();
    let _ = cases;

    // Declared roles have no client-managed / operators-only conflicts.
    let conflicts = check_client_managed_role_conflicts(&roles(), &[domain::admin_section(None)]);
    assert!(conflicts.is_empty(), "role conflicts: {conflicts:?}");
}

#[tokio::test]
async fn http_health_auth_validation_admin_and_ui_routes() {
    let client = build_test_client();

    // Health endpoints are open.
    let live = client.get("/health/live").await;
    assert_eq!(live.status, 200);
    assert_eq!(live.json::<Value>().unwrap()["status"], "UP");

    let ready = client.get("/health/ready").await;
    assert_eq!(ready.status, 200);
    assert_eq!(ready.json::<Value>().unwrap()["status"], "UP");

    // UI-kit CSS asset is embedded and served.
    let css = client.get("/fw-ui/kit.css").await;
    assert_eq!(css.status, 200);

    // Unauthenticated API and UI routes answer 401.
    assert_eq!(client.get("/api/sample-items").await.status, 401);
    assert_eq!(client.get("/sample-items").await.status, 401);

    // Authenticated caller without permission answers 403.
    let mut no_perm = Request::new(Method::GET, "/api/sample-items");
    no_perm
        .headers
        .insert("x-test-perms", HeaderValue::from_static(""));
    assert_eq!(client.send(no_perm).await.status, 403);

    // Authenticated reader can list API and view server-rendered UI page.
    let mut list_req = Request::new(Method::GET, "/api/sample-items");
    list_req.headers.insert(
        "x-test-perms",
        HeaderValue::from_static(domain::READ_PERMISSION),
    );
    let list_resp = client.send(list_req).await;
    assert_eq!(list_resp.status, 200);
    assert_eq!(list_resp.json::<Value>().unwrap()["items"], json!([]));

    let mut ui_req = Request::new(Method::GET, "/sample-items");
    ui_req.headers.insert(
        "x-test-perms",
        HeaderValue::from_static(domain::READ_PERMISSION),
    );
    let ui_resp = client.send(ui_req).await;
    assert_eq!(ui_resp.status, 200);
    assert!(ui_resp.text().contains("Sample items"));
    assert!(ui_resp.headers.contains_key("content-security-policy"));

    // Blank title is rejected with 400 validation error.
    let mut bad_open = Request::new(Method::POST, "/api/sample-items");
    bad_open.headers.insert(
        "x-test-perms",
        HeaderValue::from_static(domain::MANAGE_PERMISSION),
    );
    bad_open
        .headers
        .insert("content-type", HeaderValue::from_static("application/json"));
    bad_open.body = br#"{"title":"   "}"#.as_slice().into();
    let bad_resp = client.send(bad_open).await;
    assert_eq!(bad_resp.status, 400);

    // Admin overview endpoint answers with counts for callers holding ADMIN_VIEW_PERMISSION.
    let mut admin_req = Request::new(Method::GET, "/api/admin/sample-items/overview");
    admin_req.headers.insert(
        "x-test-perms",
        HeaderValue::from_static(domain::ADMIN_VIEW_PERMISSION),
    );
    let admin_resp = client.send(admin_req).await;
    assert_eq!(admin_resp.status, 200);
    assert_eq!(
        admin_resp.json::<Value>().unwrap(),
        json!({ "open": 0, "closed": 0 })
    );
}

#[tokio::test]
#[ignore = "requires Docker or FW_TEST_DATABASE_URL"]
async fn postgres_end_to_end_use_cases_and_outbox() {
    let db = fw_test::postgres()
        .await
        .unwrap()
        .fresh_database()
        .await
        .unwrap();

    let mut app = AppBuilder::new(AppName::of(APPLICATION_CODE))
        .config_dir(concat!(env!("CARGO_MANIFEST_DIR"), "/config"))
        .environment(Environment::from_pairs([
            ("APP_ENV", "test"),
            ("DATABASE_INSTANCES_MAIN_URL", db.jdbc_url.as_str()),
            ("DATABASE_INSTANCES_MAIN_USERNAME", db.username.as_str()),
            ("DATABASE_INSTANCES_MAIN_PASSWORD", db.password.as_str()),
        ]));
    let declared = declare(&mut app);
    let mut built_services = None;
    let _built = app
        .configure()
        .await
        .unwrap()
        .build(async |boot: &mut Boot| {
            built_services = Some(build(boot, &declared).await?);
            Ok(())
        })
        .await
        .unwrap();
    let services = built_services.unwrap();

    let editor = Context::new(ClientId::new("acme").unwrap())
        .with_principal(PrincipalId::new("user-1").unwrap())
        .with_permissions(vec![
            Permission::try_from(domain::READ_PERMISSION).unwrap(),
            Permission::try_from(domain::MANAGE_PERMISSION).unwrap(),
        ]);

    let opened = services
        .use_cases
        .run(
            &services.sample_items.open,
            &editor,
            domain::OpenSampleItem::parse("First item").unwrap(),
        )
        .await
        .unwrap()
        .into_inner()
        .unwrap();

    // Closing once commits an event; closing a second time is an idempotent NoChange.
    let closed = services
        .use_cases
        .run(
            &services.sample_items.close,
            &editor,
            domain::CloseSampleItem {
                id: opened.sample_item_id.clone(),
            },
        )
        .await
        .unwrap();
    assert!(closed.into_inner().is_some());

    let second_close = services
        .use_cases
        .run(
            &services.sample_items.close,
            &editor,
            domain::CloseSampleItem {
                id: opened.sample_item_id.clone(),
            },
        )
        .await
        .unwrap();
    assert!(second_close.into_inner().is_none());

    // Another client cannot see or close the record.
    let other_client = Context::new(ClientId::new("other").unwrap())
        .with_principal(PrincipalId::new("user-2").unwrap())
        .with_permissions(vec![
            Permission::try_from(domain::MANAGE_PERMISSION).unwrap(),
        ]);
    let err = services
        .use_cases
        .run(
            &services.sample_items.close,
            &other_client,
            domain::CloseSampleItem {
                id: opened.sample_item_id,
            },
        )
        .await
        .unwrap_err();
    assert_eq!(err.kind(), ErrorKind::NotFound);

    // Outbox holds 2 EVENT + 2 AUDIT_LOG rows (second close wrote nothing).
    let counts: (i64,) = sqlx::query_as("SELECT count(*) FROM outbox_messages")
        .fetch_one(services.db.pool())
        .await
        .unwrap();
    assert_eq!(counts.0, 4);
}
