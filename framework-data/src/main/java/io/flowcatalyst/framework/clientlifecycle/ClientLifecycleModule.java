package io.flowcatalyst.framework.clientlifecycle;

import io.flowcatalyst.framework.admin.Admin;
import io.flowcatalyst.framework.admin.AdminSection;
import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Background;
import io.flowcatalyst.framework.core.Criticality;
import io.flowcatalyst.framework.core.Ids;
import io.flowcatalyst.framework.core.LoopOptions;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.database.MigrationSet;
import io.flowcatalyst.framework.http.HttpException;
import io.flowcatalyst.framework.http.NoBody;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.PathParam;
import io.flowcatalyst.framework.http.RouteOptions;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.validate.Rules;
import io.flowcatalyst.framework.validate.Validator;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.locks.LockGate;
import io.flowcatalyst.framework.locks.Locks;
import io.flowcatalyst.framework.longrun.LongRuns;
import io.flowcatalyst.framework.longrun.RunView;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.objectstore.Lister;
import io.flowcatalyst.framework.objectstore.ObjectStore;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import io.flowcatalyst.framework.protect.Protector;
import io.flowcatalyst.framework.usecase.Events;
import io.flowcatalyst.framework.usecase.UseCaseResult;
import io.flowcatalyst.framework.usecase.UseCases;
import java.time.Duration;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.function.Function;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The client lifecycle (tenant-lifecycle contract): declares the {@code client-lifecycle.*}
 * settings, claims the configuration component {@code client-lifecycle}, contributes the migration
 * set that creates {@code fw_clients} and {@code fw_client_purges}, mounts the export routes (with
 * {@link Builder#exportPermission}) and the operators-only admin section (with {@link
 * Builder#admin}), and provides the {@link ClientRegistry}.
 *
 * <p>It needs the database, use-case and long-run modules. The platform's half (the announcements,
 * the timers and the gate of deliveries) is {@code ClientLifecycleReceiverModule} in
 * framework-flowcatalyst; the gate of requests is {@code
 * app.get(AuthContextResolver.class).gateClients(registry::check)}.
 */
public final class ClientLifecycleModule implements Module {

  /** The module's id. */
  public static final String ID = "client-lifecycle";

  /** How often the reconcile runs. */
  public static final Setting<Duration> RECONCILE_INTERVAL =
      Setting.duration("client-lifecycle.reconcile-interval")
          .withDefault(Duration.ofHours(1))
          .describedAs("How often the reconcile compares the registry with the platform's listing and repairs what a lost message left (1m to 24h).");

  /** How long a replica uses a client's state without reading the table. */
  public static final Setting<Duration> CACHE_TTL =
      Setting.duration("client-lifecycle.cache-ttl")
          .withDefault(Duration.ofSeconds(15))
          .describedAs("How long a replica may use a client's state without reading the table (1s to 5m).");

  /** The shortest time between two questions to the platform about one client with no row. */
  public static final Setting<Duration> UNKNOWN_RECHECK =
      Setting.duration("client-lifecycle.unknown-recheck")
          .withDefault(Duration.ofMinutes(1))
          .describedAs("The shortest time between two questions to the platform about one client that has no row (10s to 1h).");

  /** The delay answered to a delivery for a held client. */
  public static final Setting<Duration> SUSPENDED_DEFER =
      Setting.duration("client-lifecycle.suspended-defer")
          .withDefault(Duration.ofMinutes(15))
          .describedAs("The delay answered to a delivery for a client that is held (1m to 24h).");

  /** How often the reconcile starts a failed transition again. */
  public static final Setting<Integer> TRANSITION_ATTEMPTS =
      Setting.integer("client-lifecycle.transition-attempts")
          .withDefault(5)
          .describedAs("How often the reconcile starts a failed transition again before it waits for an operator (1 to 100).");

  /** How long before the platform's date the purge starts. */
  public static final Setting<Duration> PURGE_LEAD =
      Setting.duration("client-lifecycle.purge-lead")
          .withDefault(Duration.ofHours(72))
          .describedAs("How long before the platform's date the purge starts (1h to 30 days).");

  /** The shortest time between an announcement and a purge without an operator's confirmation. */
  public static final Setting<Duration> MIN_WAIT =
      Setting.duration("client-lifecycle.min-wait")
          .withDefault(Duration.ofDays(30))
          .describedAs(
              "The shortest time between an announcement and a purge without an operator's confirmation (0 to 90 days; 0 only when"
                  + " APP_ENV is local or test).");

  /** The retention of the application's own database backups. */
  public static final Setting<Duration> BACKUP_RETENTION =
      Setting.duration("client-lifecycle.backup-retention")
          .withDefault(Duration.ofDays(30))
          .describedAs("The retention of the application's own database backups, used for the proof's date (0 to 720h).");

  /** How long a signed URL of an export file is valid. */
  public static final Setting<Duration> EXPORT_LINK_EXPIRY =
      Setting.duration("client-lifecycle.export-link-expiry")
          .withDefault(Duration.ofMinutes(5))
          .describedAs("How long a signed URL of an export file is valid (1s to 1h).");

  /** How often the first listing is tried while the registry has never been filled. */
  static final Duration FILL_INTERVAL = Duration.ofSeconds(15);

  private static final Logger LOG = LoggerFactory.getLogger(ClientLifecycleModule.class);
  private static final Pattern LITERAL_PATH = Pattern.compile("(/[A-Za-z0-9._~-]+)+");
  private static final String ADMIN_BASE = "/api/admin/clients";
  static final PathParam<String> CLIENT = PathParam.string("client");

  private final Builder b;
  private final String base;
  private final @Nullable Operation<NoBody, RunView> startOp;
  private final @Nullable Operation<NoBody, ExportView> readOp;
  private final @Nullable AdminOps admin;

  /** The operations of the admin section. */
  private record AdminOps(
      ApplicationCode application,
      Operation<NoBody, ClientList> list,
      Operation<NoBody, ClientDetail> get,
      Operation<NoBody, ClientView> retry,
      Operation<NoBody, ClientView> confirm,
      Operation<NoBody, Reconciled> reconcile,
      Operation<NoBody, RunView> export,
      Operation<NoBody, ExportView> readExport,
      Operation<PurgeWithoutExportBody, ClientView> purge,
      AdminSection section) {}

  private ClientLifecycleModule(Builder builder) {
    this.b = builder;
    this.base = LITERAL_PATH.matcher(builder.basePath).matches() ? builder.basePath : ClientRegistry.DEFAULT_BASE_PATH;
    String perm = builder.exportPermission;
    if (perm != null) {
      this.startOp =
          Operation.post(base + "/client-export", RunView.class)
              .id("startClientExport")
              .summary("Export everything the application holds of the caller's client")
              .tag("client-export")
              .status(202)
              .requiresContext()
              .permission(perm)
              .error(422, "CLIENT_NOT_EXPORTABLE", "the client's data cannot be exported in its state")
              .error(409, "LONG_RUN_LIMIT", "too many exports are already in progress")
              .build();
      this.readOp =
          Operation.get(base + "/client-export", ExportView.class)
              .id("getClientExport")
              .summary("Read the latest export of the caller's client: its state and its files")
              .tag("client-export")
              .requiresContext()
              .permission(perm)
              .error(404, "NOT_FOUND", "the client has no export")
              .build();
    } else {
      this.startOp = null;
      this.readOp = null;
    }
    ApplicationCode app = builder.adminApplication;
    this.admin = app == null ? null : adminOps(app);
  }

  private static AdminOps adminOps(ApplicationCode app) {
    String view = ClientRegistry.viewPermission(app);
    String manage = ClientRegistry.managePermission(app);
    Operation<NoBody, ClientList> list =
        Operation.get(ADMIN_BASE, ClientList.class)
            .id("listAdminClients")
            .summary("List the clients the application serves and their states")
            .tag("admin")
            .permission(view)
            .operatorsOnly()
            .build();
    Operation<NoBody, ClientDetail> get =
        Operation.get(ADMIN_BASE + "/{client}", ClientDetail.class)
            .id("getAdminClient")
            .summary("Read one client's row and the proofs of its purges")
            .tag("admin")
            .path(CLIENT)
            .permission(view)
            .operatorsOnly()
            .error(404, "CLIENT_NOT_FOUND", "the registry has no such client")
            .build();
    Operation<NoBody, ClientView> retry =
        Operation.post(ADMIN_BASE + "/{client}/retry", ClientView.class)
            .id("retryAdminClientTransition")
            .summary("Start a failed transition of a client again")
            .tag("admin")
            .path(CLIENT)
            .permission(manage)
            .operatorsOnly()
            .error(404, "CLIENT_NOT_FOUND", "the registry has no such client")
            .error(422, "NOTHING_TO_RESTART", "no failed transition waits for an operator")
            .build();
    Operation<NoBody, ClientView> confirm =
        Operation.post(ADMIN_BASE + "/{client}/confirm-date", ClientView.class)
            .id("confirmAdminClientPurgeDate")
            .summary("Confirm an offboarding date nearer than the minimum wait")
            .tag("admin")
            .path(CLIENT)
            .permission(manage)
            .operatorsOnly()
            .error(404, "CLIENT_NOT_FOUND", "the registry has no such client")
            .error(422, "NOTHING_TO_CONFIRM", "no offboarding date waits for a confirmation")
            .build();
    Operation<NoBody, Reconciled> reconcile =
        Operation.post(ADMIN_BASE + "/reconcile", Reconciled.class)
            .id("reconcileAdminClients")
            .summary("Compare the registry with the platform's listing now")
            .tag("admin")
            .permission(manage)
            .operatorsOnly()
            .build();
    Operation<NoBody, RunView> export =
        Operation.post(ADMIN_BASE + "/{client}/export", RunView.class)
            .id("startAdminClientExport")
            .summary("Start an export of everything the application holds of a client")
            .tag("admin")
            .path(CLIENT)
            .permission(manage)
            .operatorsOnly()
            .status(202)
            .error(404, "CLIENT_NOT_FOUND", "the registry has no such client")
            .error(422, "CLIENT_NOT_EXPORTABLE", "the client's data cannot be exported in its state")
            .build();
    Operation<NoBody, ExportView> readExport =
        Operation.get(ADMIN_BASE + "/{client}/export", ExportView.class)
            .id("getAdminClientExport")
            .summary("Read the latest export of a client: its state and its files")
            .tag("admin")
            .path(CLIENT)
            .permission(manage)
            .operatorsOnly()
            .error(404, "NOT_FOUND", "the client has no export")
            .build();
    Operation<PurgeWithoutExportBody, ClientView> purge =
        Operation.post(
                ADMIN_BASE + "/{client}/purge-without-export",
                Validator.of(PurgeWithoutExportBody.class).field("confirm", PurgeWithoutExportBody::confirm, Rules.maxLength(100)),
                ClientView.class)
            .id("purgeAdminClientWithoutExport")
            .summary("Let the purge of an offboarding start without its export")
            .tag("admin")
            .path(CLIENT)
            .permission(manage)
            .operatorsOnly()
            .error(404, "CLIENT_NOT_FOUND", "the registry has no such client")
            .error(422, "CONFIRMATION_MISMATCH", "the confirmation is not the client's code")
            .error(422, "NOTHING_TO_FORCE", "the client is not offboarding without an export")
            .build();
    AdminSection section =
        AdminSection.of(ClientRegistry.SECTION_ID, "Clients", "/admin/clients", view)
            .icon("i-lucide-building-2")
            .description("The clients the application serves, their states, failed transitions, exports and the proofs of purges.")
            .operatorsOnly()
            .serving(list, get, retry, confirm, reconcile, export, readExport, purge);
    return new AdminOps(app, list, get, retry, confirm, reconcile, export, readExport, purge, section);
  }

  /**
   * A builder of the module.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("client-lifecycle");
    app.declare(RECONCILE_INTERVAL);
    app.declare(CACHE_TTL);
    app.declare(UNKNOWN_RECHECK);
    app.declare(SUSPENDED_DEFER);
    app.declare(TRANSITION_ATTEMPTS);
    app.declare(PURGE_LEAD);
    app.declare(MIN_WAIT);
    app.declare(BACKUP_RETENTION);
    app.declare(EXPORT_LINK_EXPIRY);
    MigrationSet.contribute(app, ClientLifecycleModule.class, "db/migration/client-lifecycle");
    if (startOp != null && readOp != null) {
      OpenApi.declare(app, startOp, readOp);
    }
    AdminOps a = admin;
    if (a != null) {
      OpenApi.name(app, ClientView.class, "AdminClient");
      OpenApi.name(app, ClientList.class, "AdminClientList");
      OpenApi.name(app, ClientDetail.class, "AdminClientDetail");
      OpenApi.name(app, PurgeRecord.class, "AdminClientPurgeRecord");
      OpenApi.name(app, HookCount.class, "AdminClientHookCount");
      OpenApi.name(app, Reconciled.class, "AdminClientsReconciled");
      OpenApi.name(app, PurgeWithoutExportBody.class, "AdminClientPurgeWithoutExportBody");
      Admin.section(app, a.section());
    }
    app.provide(ClientRegistry.class, this::build);
  }

  private static void range(List<Problem> problems, Setting<Duration> setting, Duration value, Duration min, Duration max) {
    if (value.compareTo(min) < 0 || value.compareTo(max) > 0) {
      problems.add(Problem.of(ID, setting.key(), "must be " + min + " to " + max + ", was " + value));
    }
  }

  private ClientRegistry build(Lookup lookup) {
    Config config = lookup.get(Config.class);
    List<Problem> problems = new ArrayList<>();
    if (!LITERAL_PATH.matcher(b.basePath).matches()) {
      problems.add(Problem.of(ID, null, "the base path \"" + b.basePath + "\" must be literal segments such as /api"));
    }
    ClientRegistry.Settings settings =
        new ClientRegistry.Settings(
            config.get(RECONCILE_INTERVAL),
            config.get(CACHE_TTL),
            config.get(UNKNOWN_RECHECK),
            config.get(SUSPENDED_DEFER),
            config.get(TRANSITION_ATTEMPTS),
            config.get(PURGE_LEAD),
            config.get(MIN_WAIT),
            config.get(BACKUP_RETENTION),
            config.get(EXPORT_LINK_EXPIRY));
    range(problems, RECONCILE_INTERVAL, settings.reconcileEvery(), Duration.ofMinutes(1), Duration.ofHours(24));
    range(problems, CACHE_TTL, settings.cacheTtl(), Duration.ofSeconds(1), Duration.ofMinutes(5));
    range(problems, UNKNOWN_RECHECK, settings.unknownRecheck(), Duration.ofSeconds(10), Duration.ofHours(1));
    range(problems, SUSPENDED_DEFER, settings.suspendedDefer(), Duration.ofMinutes(1), Duration.ofHours(24));
    if (settings.attempts() < 1 || settings.attempts() > 100) {
      problems.add(Problem.of(ID, TRANSITION_ATTEMPTS.key(), "must be 1 to 100, was " + settings.attempts()));
    }
    range(problems, PURGE_LEAD, settings.purgeLead(), Duration.ofHours(1), Duration.ofDays(30));
    range(problems, MIN_WAIT, settings.minWait(), Duration.ZERO, Duration.ofDays(90));
    range(problems, BACKUP_RETENTION, settings.backupRetention(), Duration.ZERO, Duration.ofDays(30));
    range(problems, EXPORT_LINK_EXPIRY, settings.linkExpiry(), Duration.ofSeconds(1), Duration.ofHours(1));
    String env = config.environment();
    if (settings.minWait().isZero() && !env.equals("local") && !env.equals("test")) {
      problems.add(
          Problem.of(
              ID,
              MIN_WAIT.key(),
              "may be 0s only when APP_ENV is local or test (it is '"
                  + env
                  + "'): one mistaken or stolen account on the platform must not be able to erase a client within the hour"));
    }
    boolean needStores = b.objectStores || b.exportStore != null || !b.prefixes.isEmpty();
    ObjectStores stores = needStores ? lookup.get(ObjectStores.class) : null;
    String exportStore = b.exportStore;
    if (exportStore != null && stores != null && !stores.names().contains(exportStore)) {
      problems.add(Problem.of(ID, null, "the export store '" + exportStore + "' is not a configured object store"));
    }
    ClientId probe = new ClientId("c1");
    for (TransitionRuns.PurgePrefix prefix : b.prefixes) {
      String key = "purgePrefix " + prefix.store();
      if (stores == null || !stores.names().contains(prefix.store())) {
        problems.add(Problem.of(ID, key, "the store '" + prefix.store() + "' is not a configured object store"));
        continue;
      }
      ObjectStore store = stores.get(prefix.store());
      if (!(store instanceof Lister)) {
        problems.add(Problem.of(ID, key, "the store cannot list its keys, so the purge cannot find what to delete"));
      }
      String problem = ClientRegistry.checkPrefix(prefix.of().apply(probe), probe);
      if (problem != null) {
        problems.add(Problem.of(ID, key, problem));
      }
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    return new ClientRegistry(
        new ClientRegistry.Parts(
            lookup.get(Databases.class).defaultInstance(),
            lookup.get(LongRuns.class),
            lookup.get(UseCases.class),
            lookup.get(InstantSource.class),
            lookup.get(Ids.class),
            lookup.get(Events.class),
            lookup.get(Metrics.class),
            stores,
            b.protector ? lookup.get(Protector.class) : null,
            exportStore,
            List.copyOf(b.prefixes),
            b.adopt,
            b.statics,
            b.exportPermission,
            b.adminApplication == null ? "app" : b.adminApplication.value(),
            settings));
  }

  @Override
  public void boot(App app) throws Exception {
    ClientRegistry registry = app.get(ClientRegistry.class);
    app.name().ifPresent(registry::nameApplication);
    LongRuns runs = app.get(LongRuns.class);
    TransitionRuns t = registry.transitions();
    runs.handle(TransitionRuns.TRANSITION_KIND, t::transitionStep);
    runs.handle(TransitionRuns.EXPORT_KIND, t::exportStep);
    int n = registry.countRows();
    if (n > 0) {
      registry.markFilled();
    }
    app.health()
        .add(
            ID,
            () -> {
              if (!registry.filled()) {
                throw new IllegalStateException("the registry of clients has never been filled from the platform");
              }
            },
            Criticality.CRITICAL);
    app.health().add(ID + "-freshness", registry::freshness, Criticality.INFORMATIONAL);
    bindRoutes(app.get(Routes.class).forModule(ID), registry, runs);
    if (registry.isStatic()) {
      return;
    }
    if (n > 0) {
      LOG.atInfo().addKeyValue("clients", n).log("client lifecycle: starting with the registry as it is; the platform has not been asked yet");
    }
    Background background = app.get(Background.class);
    background.loop(
        ClientRegistry.FILL_LOOP_NAME,
        LoopOptions.every(FILL_INTERVAL),
        tick -> {
          if (!registry.filled()) {
            registry.reconcile();
          }
        });
    Duration every = app.config().get(RECONCILE_INTERVAL);
    Duration first = every.compareTo(Duration.ofMinutes(1)) < 0 ? every : Duration.ofMinutes(1);
    LoopOptions options = LoopOptions.every(every).initialDelay(first).jitter(every.dividedBy(10));
    if (b.locks) {
      options = options.gatedBy(LockGate.service(app.get(Locks.class), ClientRegistry.RECONCILE_LOCK_NAME, every.multipliedBy(2)));
    }
    background.loop(ClientRegistry.RECONCILE_LOOP_NAME, options, tick -> registry.reconcile());
  }

  @Override
  public void started(App app) throws Exception {
    ClientRegistry registry = app.get(ClientRegistry.class);
    if (registry.isStatic()) {
      registry.startStatic();
    } else {
      registry.seal();
    }
  }

  private static <R> Outcome<R> failed(UseCaseResult<ClientEvent> result) {
    if (result instanceof UseCaseResult.Failed<ClientEvent> f) {
      return Outcome.failed(f.error());
    }
    throw new IllegalStateException("not a failure");
  }

  private static ClientId clientIn(io.flowcatalyst.framework.http.OperationRequest<?> request) {
    try {
      ClientId client = new ClientId(request.path(CLIENT));
      if (client.equals(ClientId.PLATFORM)) {
        throw new HttpException(404, "CLIENT_NOT_FOUND", "There is no such client.");
      }
      return client;
    } catch (IllegalArgumentException e) {
      throw new HttpException(404, "CLIENT_NOT_FOUND", "There is no such client.");
    }
  }

  private static Outcome<ClientView> view(ClientRegistry registry, ClientId client) throws java.sql.SQLException {
    registry.forget(client);
    return registry
        .state(client)
        .<Outcome<ClientView>>map(c -> Outcome.ok(ClientView.of(c)))
        .orElseGet(() -> Outcome.failed(404, "CLIENT_NOT_FOUND", "There is no such client."));
  }

  private static Outcome<RunView> accepted(ClientRegistry registry, LongRuns runs, Context cx, UseCaseResult<ClientEvent> result)
      throws java.sql.SQLException {
    if (result instanceof UseCaseResult.Committed<ClientEvent> c && c.event().exportRunId() != null) {
      return runs.accepted(cx, c.event().exportRunId());
    }
    if (result instanceof UseCaseResult.Failed<ClientEvent>) {
      return failed(result);
    }
    return Outcome.failed(422, "NOTHING_TO_EXPORT", "This application exports nothing.");
  }

  private void bindRoutes(Routes routes, ClientRegistry registry, LongRuns runs) {
    Operation<NoBody, RunView> start = startOp;
    Operation<NoBody, ExportView> read = readOp;
    String perm = b.exportPermission;
    if (start != null && read != null && perm != null) {
      RouteOptions open = RouteOptions.openToHeldClients();
      routes.bind(start, r -> accepted(registry, runs, r.context(), registry.startExport(r.context())), open);
      routes.bind(
          read,
          r ->
              registry
                  .latestExport(r.context())
                  .<Outcome<ExportView>>map(Outcome::ok)
                  .orElseGet(() -> Outcome.failed(404, "NOT_FOUND", "There is no export.")),
          open);
      routes.get(
          base + "/client-export/files/{hook}/{name}",
          r -> {
            Context cx = r.context();
            if (!cx.hasPermission(perm)) {
              throw new HttpException(403, "FORBIDDEN", "this needs the permission " + perm);
            }
            return registry.file(cx, r.pathParam("hook"), r.pathParam("name"));
          },
          open);
    }
    AdminOps a = admin;
    if (a == null) {
      return;
    }
    routes.bind(a.list(), r -> Outcome.ok(new ClientList(registry.readAll().stream().map(ClientView::of).toList())));
    routes.bind(
        a.get(),
        r -> {
          ClientId client = clientIn(r);
          Outcome<ClientView> v = view(registry, client);
          if (v instanceof Outcome.Ok<ClientView> ok) {
            return Outcome.ok(new ClientDetail(ok.value(), registry.proofs(client)));
          }
          return Outcome.failed(404, "CLIENT_NOT_FOUND", "There is no such client.");
        });
    routes.bind(
        a.retry(),
        r -> {
          ClientId client = clientIn(r);
          UseCaseResult<ClientEvent> out = registry.retryTransition(r.context(), client);
          return out instanceof UseCaseResult.Failed<ClientEvent> ? failed(out) : view(registry, client);
        });
    routes.bind(
        a.confirm(),
        r -> {
          ClientId client = clientIn(r);
          UseCaseResult<ClientEvent> out = registry.confirmPurgeDate(r.context(), client);
          return out instanceof UseCaseResult.Failed<ClientEvent> ? failed(out) : view(registry, client);
        });
    routes.bind(a.reconcile(), r -> Outcome.ok(registry.reconcile()));
    routes.bind(
        a.export(),
        r -> {
          ClientId client = clientIn(r);
          Context ocx = r.context().forClient(client);
          return accepted(registry, runs, ocx, registry.startExport(ocx));
        });
    routes.bind(
        a.readExport(),
        r ->
            registry
                .latestExport(r.context().forClient(clientIn(r)))
                .<Outcome<ExportView>>map(Outcome::ok)
                .orElseGet(() -> Outcome.failed(404, "NOT_FOUND", "There is no export.")));
    routes.bind(
        a.purge(),
        r -> {
          ClientId client = clientIn(r);
          if (!client.value().equals(r.body().confirm())) {
            return Outcome.failed(422, "CONFIRMATION_MISMATCH", "Type the client's code to confirm.");
          }
          UseCaseResult<ClientEvent> out = registry.purgeWithoutExport(r.context(), client);
          return out instanceof UseCaseResult.Failed<ClientEvent> ? failed(out) : view(registry, client);
        });
    String manage = ClientRegistry.managePermission(a.application());
    routes.get(
        ADMIN_BASE + "/{client}/export/files/{hook}/{name}",
        r -> {
          Context cx = r.context();
          if (!cx.isPlatformOperator() || !cx.hasPermission(manage)) {
            throw new HttpException(403, "FORBIDDEN", "this is for platform operators with " + manage);
          }
          ClientId client;
          try {
            client = new ClientId(r.pathParam("client"));
          } catch (IllegalArgumentException e) {
            throw new HttpException(404, "CLIENT_NOT_FOUND", "There is no such client.");
          }
          return registry.file(cx.forClient(client), r.pathParam("hook"), r.pathParam("name"));
        },
        RouteOptions.requiresContext());
  }

  /** Builds the module. */
  public static final class Builder {

    private String basePath = ClientRegistry.DEFAULT_BASE_PATH;
    private @Nullable String exportPermission;
    private @Nullable ApplicationCode adminApplication;
    private @Nullable String exportStore;
    private boolean objectStores;
    private final List<TransitionRuns.PurgePrefix> prefixes = new ArrayList<>();
    private boolean adopt;
    private @Nullable List<ClientId> statics;
    private boolean protector;
    private boolean locks;

    private Builder() {}

    /**
     * The path the export routes are served under (default {@code /api}): literal segments, no
     * trailing slash.
     *
     * @param path the path
     * @return this builder
     */
    public Builder basePath(String path) {
      this.basePath = path;
      return this;
    }

    /**
     * Names the permission whose holders may start and fetch the export of their own client
     * (contract section 9.2). Without it the export routes are not mounted and only an operator
     * fetches an export, from the admin section.
     *
     * @param permission the permission
     * @return this builder
     */
    public Builder exportPermission(String permission) {
      this.exportPermission = permission;
      return this;
    }

    /**
     * Registers the operators-only admin section {@code clients} (contract section 13) with the
     * permissions {@code {application}:admin:clients:view} and {@code :manage}. Needs
     * framework-admin's area.
     *
     * @param application the application's code
     * @return this builder
     */
    public Builder admin(ApplicationCode application) {
      this.adminApplication = application;
      return this;
    }

    /**
     * Names the object store the export files are written to. Required when an export hook is
     * registered; needs the object-stores module.
     *
     * @param store the store's name
     * @return this builder
     */
    public Builder exportStore(String store) {
      this.exportStore = store;
      return this;
    }

    /**
     * Gives the module the object stores without naming an export store: the stores of {@link
     * #purgePrefix}, and the stores of the long runs' result objects when the long-run module was
     * given none.
     *
     * @return this builder
     */
    public Builder objectStores() {
      this.objectStores = true;
      return this;
    }

    /**
     * Registers a prefix of keys the purge deletes for a client, a page of the listing per step: the
     * prefix must contain the client's code as a whole segment and end with {@code /}. The store
     * must be able to list.
     *
     * @param store the store's name
     * @param prefix the client's prefix
     * @return this builder
     */
    public Builder purgePrefix(String store, Function<ClientId, String> prefix) {
      this.prefixes.add(new TransitionRuns.PurgePrefix(store, prefix));
      return this;
    }

    /**
     * Writes the clients found by the first listing ACTIVE at once, their onboarding hooks running
     * behind them, for an application that already had clients when it first added this module
     * (contract section 7). It applies only while the registry has never been filled.
     *
     * @return this builder
     */
    public Builder adoptExisting() {
      this.adopt = true;
      return this;
    }

    /**
     * Names the clients in code, for an application without the platform (contract section 4.5): at
     * start-up each is written and onboarded in process. A static client is never suspended or
     * offboarded.
     *
     * @param clients the clients
     * @return this builder
     */
    public Builder staticClients(ClientId... clients) {
      this.statics = List.copyOf(Arrays.asList(clients));
      return this;
    }

    /**
     * Makes the purge destroy the client's data key with the data-protection module (contract section
     * 9.4, step 4). An application with protected fields must give it.
     *
     * @return this builder
     */
    public Builder protector() {
      this.protector = true;
      return this;
    }

    /**
     * Puts the reconcile behind the service lock {@code client-lifecycle-reconcile}, so that one
     * replica runs each pass. Needs the locks module.
     *
     * @return this builder
     */
    public Builder locks() {
      this.locks = true;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public ClientLifecycleModule build() {
      return new ClientLifecycleModule(this);
    }
  }
}
