//! Application assembly: module declarations, settings, roles, auth, admin, UI views, HTTP
//! router, and CLI commands (`serve`, `openapi`, `sync`).

use std::collections::BTreeSet;
use std::io::Write;
use std::net::SocketAddr;
use std::process::ExitCode;
use std::sync::Arc;
use std::time::Duration;

use fw_admin::{AdminRegistry, AdminRuntime, register_config_section};
use fw_auth::openapi::{auth_security_schemes, get_auth_session_spec, logout_spec};
use fw_auth::{
    AuthConfig, AuthService, MemorySessionStore, PermissionMapper, PlatformJwks,
    PostgresSessionStore, Principal, SessionStore,
};
use fw_core::config::{Optional, Present, SettingHandle};
use fw_core::{
    AppBuilder, AppName, ApplicationCode, Boot, BoxFuture, Command, DeclarationCommand,
    Declarations, Module, ModuleId, Problem, Secret, StartupError,
};
use fw_db::{DatabaseDeclared, DatabaseModule, Databases, Db};
use fw_flowcatalyst::{
    PlatformClient, PlatformConfig, RoleDef, check_client_managed_role_conflicts,
};
use fw_http::openapi::{OpenApiInfo, OpenApiInput, emit};
use fw_http::{Dispatcher, DispatcherConfig, Router};
use fw_ui::kit::appshell::{AppShellProps, Brand, NavGroup, NavItem};
use fw_ui::{Assets, Views, ViewsConfig};
use fw_usecase::{Events, OutboxModule, UseCases};
use jiff::Timestamp;
use tokio::net::TcpListener;

use crate::sample_items as domain;

/// The application code on the FlowCatalyst platform.
pub const APPLICATION_CODE: &str = "sample-app";

/// Default local HTTP port.
pub const DEFAULT_PORT: u16 = 18091;

/// Configuration settings declared by this service.
pub mod service_settings {
    use fw_core::Secret;
    use fw_core::config::{Key, Optional, Present, Setting};

    use super::{APPLICATION_CODE, DEFAULT_PORT};

    /// HTTP listening port (`HTTP_PORT`).
    pub const HTTP_PORT: Setting<u16, Present> =
        Setting::new(Key::of("http.port"), "Local HTTP port.").default(DEFAULT_PORT);

    /// OIDC issuer URL (`AUTH_ISSUER`).
    pub const AUTH_ISSUER: Setting<String, Present> =
        Setting::new(Key::of("auth.issuer"), "Platform OIDC issuer URL.")
            .default("http://localhost:8080");

    /// Public OIDC login client id (`AUTH_CLIENT_ID`).
    pub const AUTH_CLIENT_ID: Setting<String, Present> = Setting::new(
        Key::of("auth.client-id"),
        "Public OIDC client id for browser login.",
    )
    .default("sample-app-web");

    /// Public base URL of this application (`AUTH_PUBLIC_BASE_URL`).
    pub const AUTH_PUBLIC_BASE_URL: Setting<String, Present> = Setting::new(
        Key::of("auth.public-base-url"),
        "Public base URL for OIDC callbacks.",
    )
    .default("http://localhost:18091");

    /// Whether the FlowCatalyst platform client is enabled (`FLOWCATALYST_ENABLED`).
    pub const FC_ENABLED: Setting<bool, Present> = Setting::new(
        Key::of("flowcatalyst.enabled"),
        "Enable FlowCatalyst platform integration.",
    )
    .default(false);

    /// Application code on the platform (`FLOWCATALYST_APPLICATION`).
    pub const FC_APPLICATION: Setting<String, Present> = Setting::new(
        Key::of("flowcatalyst.application"),
        "Application code on the FlowCatalyst platform.",
    )
    .default(APPLICATION_CODE);

    /// Platform base URL (`FLOWCATALYST_BASE_URL`).
    pub const FC_BASE_URL: Setting<String, Present> = Setting::new(
        Key::of("flowcatalyst.base-url"),
        "FlowCatalyst platform base URL.",
    )
    .default("http://localhost:8080");

    /// Service account client id (`FLOWCATALYST_CLIENT_ID`).
    pub const FC_CLIENT_ID: Setting<String, Present> = Setting::new(
        Key::of("flowcatalyst.client-id"),
        "Service account OAuth2 client id.",
    )
    .default("");

    /// Service account client secret (`FLOWCATALYST_CLIENT_SECRET`).
    pub const FC_CLIENT_SECRET: Setting<Secret, Optional> = Setting::new(
        Key::of("flowcatalyst.client-secret"),
        "Service account OAuth2 client secret.",
    );

    /// Public base URL for platform webhook deliveries (`FLOWCATALYST_SUBSCRIPTION_TARGET_BASE_URL`).
    pub const FC_TARGET_BASE_URL: Setting<String, Present> = Setting::new(
        Key::of("flowcatalyst.subscription-target-base-url"),
        "Public base URL for FlowCatalyst dispatch targets.",
    )
    .default("http://localhost:18091");

    /// Whether webhook receivers are enabled (`FLOWCATALYST_RECEIVERS_ENABLED`).
    pub const FC_RECEIVERS_ENABLED: Setting<bool, Present> = Setting::new(
        Key::of("flowcatalyst.receivers.enabled"),
        "Enable FlowCatalyst webhook receivers.",
    )
    .default(false);

    /// HMAC signing secret for webhook deliveries (`FLOWCATALYST_RECEIVERS_SIGNING_SECRET`).
    pub const FC_SIGNING_SECRET: Setting<Secret, Optional> = Setting::new(
        Key::of("flowcatalyst.receivers.signing-secret"),
        "HMAC signing secret for FlowCatalyst deliveries.",
    );

    /// Optional bearer token for webhook deliveries (`FLOWCATALYST_RECEIVERS_BEARER_TOKEN`).
    pub const FC_BEARER_TOKEN: Setting<Secret, Optional> = Setting::new(
        Key::of("flowcatalyst.receivers.bearer-token"),
        "Optional bearer token for FlowCatalyst deliveries.",
    );
}

/// Handles for this service's declared settings.
#[derive(Clone, Copy)]
pub struct ServiceSettingsDeclared {
    /// `http.port`.
    pub http_port: SettingHandle<u16, Present>,
    /// `auth.issuer`.
    pub auth_issuer: SettingHandle<String, Present>,
    /// `auth.client-id`.
    pub auth_client_id: SettingHandle<String, Present>,
    /// `auth.public-base-url`.
    pub auth_public_base_url: SettingHandle<String, Present>,
    /// `flowcatalyst.enabled`.
    pub fc_enabled: SettingHandle<bool, Present>,
    /// `flowcatalyst.application`.
    pub fc_application: SettingHandle<String, Present>,
    /// `flowcatalyst.base-url`.
    pub fc_base_url: SettingHandle<String, Present>,
    /// `flowcatalyst.client-id`.
    pub fc_client_id: SettingHandle<String, Present>,
    /// `flowcatalyst.client-secret`.
    pub fc_client_secret: SettingHandle<Secret, Optional>,
    /// `flowcatalyst.subscription-target-base-url`.
    pub fc_target_base_url: SettingHandle<String, Present>,
    /// `flowcatalyst.receivers.enabled`.
    pub fc_receivers_enabled: SettingHandle<bool, Present>,
    /// `flowcatalyst.receivers.signing-secret`.
    pub fc_signing_secret: SettingHandle<Secret, Optional>,
    /// `flowcatalyst.receivers.bearer-token`.
    pub fc_bearer_token: SettingHandle<Secret, Optional>,
}

/// Declares the service's HTTP, auth and FlowCatalyst settings, auth session migrations, and the
/// `openapi` declaration-phase command.
#[derive(Debug, Default, Clone, Copy)]
pub struct ServiceConfigModule;

impl Module for ServiceConfigModule {
    type Declared = ServiceSettingsDeclared;

    fn id(&self) -> ModuleId {
        ModuleId::of("service-config")
    }

    fn declare(self, d: &mut Declarations<'_>) -> Self::Declared {
        d.claim_component("http");
        d.claim_component("auth");
        d.claim_component("flowcatalyst");
        d.migrations(fw_auth::migration_set());
        d.declaration_command(OpenApiCommand);
        ServiceSettingsDeclared {
            http_port: d.setting(service_settings::HTTP_PORT),
            auth_issuer: d.setting(service_settings::AUTH_ISSUER),
            auth_client_id: d.setting(service_settings::AUTH_CLIENT_ID),
            auth_public_base_url: d.setting(service_settings::AUTH_PUBLIC_BASE_URL),
            fc_enabled: d.setting(service_settings::FC_ENABLED),
            fc_application: d.setting(service_settings::FC_APPLICATION),
            fc_base_url: d.setting(service_settings::FC_BASE_URL),
            fc_client_id: d.setting(service_settings::FC_CLIENT_ID),
            fc_client_secret: d.setting(service_settings::FC_CLIENT_SECRET),
            fc_target_base_url: d.setting(service_settings::FC_TARGET_BASE_URL),
            fc_receivers_enabled: d.setting(service_settings::FC_RECEIVERS_ENABLED),
            fc_signing_secret: d.setting(service_settings::FC_SIGNING_SECRET),
            fc_bearer_token: d.setting(service_settings::FC_BEARER_TOKEN),
        }
    }
}

/// Declaration-phase `openapi` command (runs with no database or network).
struct OpenApiCommand;

impl DeclarationCommand for OpenApiCommand {
    fn name(&self) -> &'static str {
        "openapi"
    }

    fn run(&self, _args: Vec<String>, out: &mut dyn Write) -> ExitCode {
        match openapi_json() {
            Ok(doc) => {
                if write!(out, "{doc}").is_err() {
                    return ExitCode::FAILURE;
                }
                ExitCode::SUCCESS
            }
            Err(err) => {
                writeln!(std::io::stderr(), "openapi: {err}").ok();
                ExitCode::FAILURE
            }
        }
    }
}

/// Declared module handles collected before configuration loads.
#[derive(Clone, Copy)]
pub struct Declared {
    /// Database module handle.
    pub database: DatabaseDeclared,
    /// Service settings handle.
    pub settings: ServiceSettingsDeclared,
}

/// Declares all modules of this service onto `app`.
pub fn declare(app: &mut AppBuilder) -> Declared {
    let database = app.module(DatabaseModule);
    app.module(OutboxModule);
    app.module(domain::SampleItemsModule);
    let settings = app.module(ServiceConfigModule);
    Declared { database, settings }
}

/// Creates a new [`AppBuilder`] for this service with all modules declared.
#[must_use]
pub fn new_app() -> (AppBuilder, Declared) {
    let mut app = AppBuilder::new(AppName::of(APPLICATION_CODE));
    let declared = declare(&mut app);
    (app, declared)
}

/// Roles declared by this service for FlowCatalyst sync and local permission mapping.
#[must_use]
pub fn roles() -> Vec<RoleDef> {
    vec![
        RoleDef {
            name: "sample-app:viewer".to_owned(),
            display_name: "Viewer".to_owned(),
            description: Some("List and read sample items.".to_owned()),
            client_managed: true,
            permissions: vec![domain::READ_PERMISSION.to_owned()],
        },
        RoleDef {
            name: "sample-app:editor".to_owned(),
            display_name: "Editor".to_owned(),
            description: Some("Open and close sample items.".to_owned()),
            client_managed: true,
            permissions: vec![
                domain::READ_PERMISSION.to_owned(),
                domain::MANAGE_PERMISSION.to_owned(),
            ],
        },
        RoleDef {
            name: "sample-app:admin".to_owned(),
            display_name: "Administrator".to_owned(),
            description: Some("Access the sample-app admin area.".to_owned()),
            client_managed: false,
            permissions: vec![
                domain::READ_PERMISSION.to_owned(),
                domain::MANAGE_PERMISSION.to_owned(),
                "sample-app:admin:*:*".to_owned(),
            ],
        },
    ]
}

/// Maps platform scopes and declared roles to effective permissions.
#[must_use]
pub fn permission_mapper() -> PermissionMapper {
    let role_defs = roles();
    Arc::new(move |principal: &Principal| {
        let mut perms: BTreeSet<String> = principal.scopes.iter().cloned().collect();
        for role in &principal.roles {
            if let Some(def) = role_defs.iter().find(|r| r.name == *role) {
                perms.extend(def.permissions.iter().cloned());
            }
        }
        perms.into_iter().collect()
    })
}

/// Builds the server-rendered UI [`Views`] renderer with the application shell.
///
/// # Errors
///
/// Returns an error if view configuration fails validation.
pub fn build_views(plain_http_cookies: bool) -> Result<Arc<Views>, String> {
    let assets = Arc::new(Assets::load());
    let mut cfg = ViewsConfig {
        title_suffix: " - Sample Title".to_owned(),
        login_path: Some("/auth/login".to_owned()),
        plain_http_cookies,
        ..ViewsConfig::default()
    };
    cfg = cfg.with_shell(|_headers| AppShellProps {
        logo_href: "/sample-items".to_owned(),
        nav: vec![NavGroup {
            label: String::new(),
            key: String::new(),
            icon: String::new(),
            items: vec![NavItem {
                label: "Sample items".to_owned(),
                href: "/sample-items".to_owned(),
                icon: "layers".to_owned(),
                current: true,
            }],
        }],
        brand: Brand {
            name: "Sample Title".to_owned(),
            ..Brand::default()
        },
        ..AppShellProps::default()
    });
    Views::new(assets, cfg)
        .map(Arc::new)
        .map_err(|e| e.to_string())
}

/// Emits the deterministic OpenAPI 3.1 document for all declared operations of this service.
///
/// # Errors
///
/// Returns an error if OpenAPI validation or serialization fails.
pub fn openapi_json() -> Result<String, String> {
    let app_code = ApplicationCode::try_from(APPLICATION_CODE).map_err(|e| e.to_string())?;
    let health = Arc::new(fw_core::health::Health::new(
        Duration::from_secs(2),
        Vec::new(),
        Vec::new(),
    ));
    let runtime = AdminRuntime {
        application: app_code,
        framework: Some("flowcatalyst-rust".to_owned()),
        environment: "local".to_owned(),
        started_at: Timestamp::UNIX_EPOCH,
        health,
    };
    let admin = AdminRegistry::new(runtime, false);
    register_config_section(&admin, Arc::new(Vec::new()), false);
    admin.section(domain::admin_section(None));

    let mut ops = domain::api_operations();
    for sec in admin.sections() {
        for op in sec.operations {
            ops.push(op.spec);
        }
    }
    ops.push(get_auth_session_spec());
    ops.push(logout_spec());

    let bytes = emit(OpenApiInput {
        info: Some(OpenApiInfo::new(APPLICATION_CODE, "1")),
        operations: ops,
        security: auth_security_schemes(false),
        problems: Vec::new(),
        operations_only: false,
    })
    .map_err(|errs| errs.join("; "))?;
    String::from_utf8(bytes).map_err(|e| e.to_string())
}

/// Running services constructed during [`build`].
#[derive(Clone)]
pub struct AppServices {
    /// Connected databases.
    pub databases: Databases,
    /// Default database handle.
    pub db: Db,
    /// Use-case runner.
    pub use_cases: UseCases,
    /// `SampleItem` use cases.
    pub sample_items: domain::SampleItemUseCases,
    /// Compiled HTTP dispatcher.
    pub dispatcher: Dispatcher,
    /// Server-rendered UI views.
    pub views: Arc<Views>,
    /// FlowCatalyst platform client.
    pub platform: Arc<PlatformClient>,
    /// Configured HTTP port.
    pub port: u16,
}

/// Builds every service in linear order, registers the HTTP server lifecycle action and the
/// `sync` command on `boot`, and returns [`AppServices`].
///
/// # Errors
///
/// Returns [`StartupError`] on any database, auth, admin, UI, or routing configuration error.
pub async fn build(boot: &mut Boot, declared: &Declared) -> Result<AppServices, StartupError> {
    let dbs = Databases::connect(boot, &declared.database).await?;
    dbs.migrate(boot).await?;
    let db = dbs.require_default("app")?.clone();

    let use_cases = UseCases::build(boot, &dbs)?;
    let events = Events::new(boot.clock(), boot.ids().clone());
    let sample_items = domain::SampleItemUseCases::new(boot.ids().clone(), boot.clock(), events);

    let cfg = boot.config();
    let port = cfg.get(declared.settings.http_port);
    let env_name = cfg.environment().to_owned();
    let allow_plain_http = env_name == "local" || env_name == "test";

    let app_code = ApplicationCode::try_from(cfg.get(declared.settings.fc_application).as_str())
        .map_err(|e| startup_problem("flowcatalyst.application", e.to_string()))?;

    let platform_cfg = PlatformConfig {
        enabled: cfg.get(declared.settings.fc_enabled),
        base_url: cfg.get(declared.settings.fc_base_url),
        application: app_code.clone(),
        client_id: cfg.get(declared.settings.fc_client_id),
        client_secret: cfg.find(declared.settings.fc_client_secret),
        static_token: None,
        static_service_principal: None,
        timeout: Duration::from_secs(10),
    };
    let platform = Arc::new(
        PlatformClient::new(platform_cfg, boot.clock())
            .map_err(|e| startup_problem("flowcatalyst", e.to_string()))?,
    );

    let jwks = Arc::new(
        PlatformJwks::new(
            cfg.get(declared.settings.auth_issuer),
            Duration::from_secs(5),
            boot.clock(),
            allow_plain_http,
        )
        .map_err(|e| startup_problem("auth.issuer", e.to_string()))?,
    );
    let sessions: Arc<dyn SessionStore> = if env_name == "test" {
        Arc::new(MemorySessionStore::new(boot.clock()))
    } else {
        Arc::new(PostgresSessionStore::new(db.clone(), boot.clock()))
    };
    let mut auth_cfg = AuthConfig::new(
        cfg.get(declared.settings.auth_client_id),
        cfg.get(declared.settings.auth_public_base_url),
    );
    auth_cfg.secure_cookies = !allow_plain_http;
    auth_cfg.permission_mapper = permission_mapper();
    let auth = Arc::new(AuthService::new(auth_cfg, jwks, sessions, boot.clock()));

    let views = build_views(allow_plain_http).map_err(|e| startup_problem("ui", e))?;

    let admin_runtime = AdminRuntime {
        application: app_code,
        framework: Some("flowcatalyst-rust".to_owned()),
        environment: env_name.clone(),
        started_at: boot.clock().now(),
        health: Arc::new(boot.health().clone()),
    };
    let admin = AdminRegistry::new(admin_runtime, false);
    register_config_section(&admin, Arc::new(cfg.statuses().to_vec()), allow_plain_http);
    admin.section(domain::admin_section(Some(db.clone())));

    let role_conflicts = check_client_managed_role_conflicts(&roles(), &admin.sections());
    if !role_conflicts.is_empty() {
        return Err(StartupError::new(
            role_conflicts
                .into_iter()
                .map(|m| Problem::new(Some("roles"), None, m))
                .collect(),
        ));
    }

    let mut router = Router::new();
    router.openapi_info(APPLICATION_CODE, "1");
    auth.install_resolvers(&mut router);
    auth.mount(&mut router);
    views.register_routes(&mut router);
    domain::mount_routes(
        &mut router,
        Some(db.clone()),
        Some((use_cases.clone(), sample_items.clone())),
        Arc::clone(&views),
    );
    admin.mount(&mut router).map_err(|errs| {
        StartupError::new(
            errs.into_iter()
                .map(|m| Problem::new(Some("admin"), None, m))
                .collect(),
        )
    })?;

    let dispatcher = router
        .build(DispatcherConfig {
            environment: env_name,
            health: Some(boot.health().clone()),
            metrics: Some(boot.metrics().clone()),
            drain: Some(boot.drain_signal()),
            unavailability: Some(boot.unavailability().clone()),
            ..DispatcherConfig::default()
        })
        .map_err(|errs| {
            StartupError::new(
                errs.into_iter()
                    .map(|m| Problem::new(Some("http"), None, m))
                    .collect(),
            )
        })?;

    // Start the HTTP listener when serving (skipped for CLI commands like `sync`).
    let serve_dispatcher = dispatcher.clone();
    let drain = boot.drain_signal();
    boot.on_started("http-server", move || async move {
        let addr = SocketAddr::from(([0, 0, 0, 0], port));
        let listener = TcpListener::bind(addr)
            .await
            .map_err(|e| startup_problem("http.port", format!("cannot bind {addr}: {e}")))?;
        tracing::info!(%addr, "listening");
        tokio::spawn(async move {
            if let Err(err) = serve_dispatcher.serve(listener, drain).await {
                tracing::error!(error = %err, "HTTP server exited with error");
            }
        });
        Ok(())
    });

    boot.command(SyncCommand {
        platform: Arc::clone(&platform),
    });

    Ok(AppServices {
        databases: dbs,
        db,
        use_cases,
        sample_items,
        dispatcher,
        views,
        platform,
        port,
    })
}

struct SyncCommand {
    platform: Arc<PlatformClient>,
}

impl Command for SyncCommand {
    fn name(&self) -> &'static str {
        "sync"
    }

    fn run<'a>(
        &'a self,
        _args: Vec<String>,
        out: &'a mut (dyn Write + Send),
    ) -> BoxFuture<'a, ExitCode> {
        Box::pin(async move {
            if !self.platform.enabled() {
                writeln!(
                    out,
                    "flowcatalyst.enabled is false; set APP_ENV=local or FLOWCATALYST_ENABLED=true to sync."
                )
                .ok();
                return ExitCode::FAILURE;
            }
            let declared_roles = roles();
            let body = serde_json::json!({ "roles": declared_roles });
            let path = format!(
                "/api/applications/{}/roles/sync",
                self.platform.application().as_str()
            );
            match self
                .platform
                .exchange(http::Method::POST, &path, &[], Some(&body), true)
                .await
            {
                Ok(_) => {
                    if writeln!(
                        out,
                        "synced {} role(s) for {}",
                        declared_roles.len(),
                        self.platform.application().as_str()
                    )
                    .is_err()
                    {
                        return ExitCode::FAILURE;
                    }
                    ExitCode::SUCCESS
                }
                Err(err) => {
                    writeln!(out, "sync failed: {err}").ok();
                    ExitCode::FAILURE
                }
            }
        })
    }
}

fn startup_problem(key: &str, message: String) -> StartupError {
    StartupError::new(vec![Problem::new(Some("app"), Some(key), message)])
}
