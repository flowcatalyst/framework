package io.flowcatalyst.framework.clientlifecycle;

import static org.assertj.core.api.Assertions.assertThat;

import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.PrincipalId;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.database.DatabaseModule;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.locks.LockStores;
import io.flowcatalyst.framework.locks.LocksModule;
import io.flowcatalyst.framework.doclinks.DocumentLinksModule;
import io.flowcatalyst.framework.http.ratelimit.KeyResolvers;
import io.flowcatalyst.framework.http.ratelimit.MemoryRateLimiter;
import io.flowcatalyst.framework.http.ratelimit.RateLimit;
import io.flowcatalyst.framework.http.ratelimit.RateLimitPolicy;
import io.flowcatalyst.framework.longrun.LongRunModule;
import io.flowcatalyst.framework.longrun.LongRuns;
import io.flowcatalyst.framework.objectstore.ListOptions;
import io.flowcatalyst.framework.objectstore.ObjectStore;
import io.flowcatalyst.framework.objectstore.ObjectStoreCapabilities;
import io.flowcatalyst.framework.objectstore.ObjectStoreFactories;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import io.flowcatalyst.framework.objectstore.ObjectStoresModule;
import io.flowcatalyst.framework.objectstore.Page;
import io.flowcatalyst.framework.partitions.Partitions;
import io.flowcatalyst.framework.partitions.PartitionsModule;
import io.flowcatalyst.framework.partitions.Retention;
import io.flowcatalyst.framework.protect.ProtectModule;
import io.flowcatalyst.framework.protect.ProtectedField;
import io.flowcatalyst.framework.protect.ProtectedValue;
import io.flowcatalyst.framework.protect.Protector;
import io.flowcatalyst.framework.secrets.MemorySecretStore;
import io.flowcatalyst.framework.secrets.SecretStores;
import io.flowcatalyst.framework.secrets.SecretsModule;
import io.flowcatalyst.framework.usecase.OutboxModule;
import io.flowcatalyst.framework.usecase.UseCaseModule;
import java.io.ByteArrayInputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.Connection;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.SQLException;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Function;
import javax.sql.DataSource;
import org.jspecify.annotations.Nullable;

/**
 * An application with the client lifecycle, on a database of its own: the Go rig of {@code
 * harness_test.go}. Its hooks: onboarding writes a first ticket with a protected note; suspension
 * and return count; the export writes the tickets as CSV; the purge deletes them.
 */
final class Rig implements AutoCloseable {

  static final Instant T0 = Instant.parse("2026-12-04T09:00:00Z");
  static final ClientId ACME = new ClientId("acme");
  static final ClientId BETA = new ClientId("beta");
  static final Duration DAY = Duration.ofDays(1);
  static final ProtectedField NOTE = ProtectedField.of("ticket.note");
  static final String EXPORT_PERM = "orders:client:data:export";
  static final String MANAGE = "orders:admin:clients:manage";

  /** What the rig is started with. */
  record Options(
      Map<String, String> env,
      @Nullable List<ClientId> statics,
      boolean adopt,
      boolean noHooks,
      boolean noExport,
      @Nullable Function<ClientId, String> prefix) {

    static Options defaults() {
      return new Options(Map.of(), null, false, false, false, null);
    }

    Options env(String key, String value) {
      Map<String, String> m = new LinkedHashMap<>(env);
      m.put(key, value);
      return new Options(m, statics, adopt, noHooks, noExport, prefix);
    }

    Options statics(ClientId... clients) {
      return new Options(env, List.of(clients), adopt, noHooks, noExport, prefix);
    }

    Options adopting() {
      return new Options(env, statics, true, noHooks, noExport, prefix);
    }

    Options withoutHooks() {
      return new Options(env, statics, adopt, true, noExport, prefix);
    }

    Options prefix(Function<ClientId, String> value) {
      return new Options(env, statics, adopt, noHooks, noExport, value);
    }
  }

  final TestClock clock = new TestClock(T0);
  final App app;
  final ClientRegistry registry;
  final LongRuns runs;
  final ObjectStores stores;
  final Protector protector;
  final DataSource dataSource;
  final @Nullable ClientLifecycleTestPlatform platform;

  final AtomicInteger onboarded = new AtomicInteger();
  final AtomicInteger suspended = new AtomicInteger();
  final AtomicInteger resumed = new AtomicInteger();
  final AtomicBoolean failOn = new AtomicBoolean();
  final AtomicBoolean failExport = new AtomicBoolean();

  private Rig(Options o, Path dir) throws Exception {
    String database = Pg.newDatabase();
    // the application's own table: tickets, with a protected note
    Pg.fixture()
        .execute(database, "CREATE TABLE tickets (client_id text NOT NULL, id int NOT NULL, note text NOT NULL, PRIMARY KEY (client_id, id))");
    Files.createDirectories(dir);
    var pg = Pg.fixture();
    Files.writeString(
        dir.resolve("application.yaml"),
        """
        database:
          default: main
          instances:
            main: { url: %s, username: %s, password: %s }
        """
            .formatted(database, pg.username(), pg.password()));
    Map<String, String> env = new LinkedHashMap<>();
    env.put("APP_ENV", "test");
    env.put("LONGRUN_REPAIR_INTERVAL", "0s");
    env.put("DOCUMENT_LINKS_PUBLIC_BASE_URL", "https://app.example.test");
    env.putAll(o.env());
    ClientLifecycleModule.Builder cl =
        ClientLifecycleModule.builder().exportPermission(EXPORT_PERM).protector().objectStores();
    Function<ClientId, String> prefix = o.prefix() == null ? c -> "clients/" + c.value() + "/" : o.prefix();
    cl.purgePrefix("files", prefix);
    if (!o.noExport()) {
      cl.exportStore("exports");
    }
    List<ClientId> statics = o.statics();
    if (statics != null) {
      cl.staticClients(statics.toArray(ClientId[]::new));
    }
    if (o.adopt()) {
      cl.adoptExisting();
    }
    AppBuilder b =
        App.builder()
            .name("orders")
            .configDirectory(dir)
            .environment(env)
            .instantSource(clock)
            .shutdownHook(false)
            .module(routesModule())
            .module(new DatabaseModule())
            .module(new OutboxModule())
            .module(new UseCaseModule())
            .module(
                PartitionsModule.builder()
                    .table(LongRunModule.table(Retention.dropAfter(Duration.ofDays(90))))
                    .table(DocumentLinksModule.table())
                    .build())
            .module(
                ObjectStoresModule.builder()
                    .store("exports", ObjectStoreFactories.memory())
                    .store("files", ObjectStoreFactories.memory())
                    .defaultStore("files")
                    .build())
            .module(SecretsModule.builder().store("keys", SecretStores.memory(new MemorySecretStore())).build())
            .module(LocksModule.builder().store("main", LockStores.memory()).build())
            .module(ProtectModule.builder().field(NOTE).locks().build())
            .module(LongRunModule.builder().objectStores().build())
            .module(cl.build())
            // document links, gated by the registry as the module's documentation shows
            .module(
                DocumentLinksModule.builder()
                    .limit(
                        RateLimit.by(
                                MemoryRateLimiter.create("document-links", new RateLimitPolicy(100, Duration.ofMinutes(1), 100)),
                                KeyResolvers.clientAddress())
                            .build())
                    .clientGate(lookup -> lookup.get(ClientRegistry.class)::onlyActive)
                    .build());
    if (!o.noHooks()) {
      b.module(hooksModule(!o.noExport()));
    }
    AtomicReference<ClientLifecycleTestPlatform> connected = new AtomicReference<>();
    if (statics == null) {
      // connected while the application boots, as the receiving module does, before the loops run
      b.module(platformModule(connected));
    }
    this.app = b.start();
    this.registry = app.get(ClientRegistry.class);
    this.runs = app.get(LongRuns.class);
    this.stores = app.get(ObjectStores.class);
    this.protector = app.get(Protector.class);
    this.dataSource = app.get(Databases.class).defaultInstance().dataSource();
    this.platform = connected.get();
  }

  private Module platformModule(AtomicReference<ClientLifecycleTestPlatform> connected) {
    return new Module() {
      @Override
      public String id() {
        return "platform";
      }

      @Override
      public void boot(App app) {
        LongRuns lr = app.get(LongRuns.class);
        lr.deliverTo("orders", URI.create("https://orders.test/fc/dispatch/long-runs"));
        connected.set(
            ClientLifecycleTestPlatform.of(
                app.get(ClientRegistry.class), lr, app.get(Databases.class).defaultInstance().dataSource(), clock, "orders"));
      }
    };
  }

  static Rig start(Options o, Path dir) throws Exception {
    return new Rig(o, dir);
  }

  static Module routesModule() {
    return new Module() {
      @Override
      public String id() {
        return "http";
      }

      @Override
      public void register(AppBuilder app) {
        app.provide(Routes.class, lookup -> new Routes());
      }
    };
  }

  record None() {}

  private Module hooksModule(boolean export) {
    return new Module() {
      @Override
      public String id() {
        return "orders";
      }

      @Override
      public void boot(App app) {
        ClientRegistry r = app.get(ClientRegistry.class);
        Protector prot = app.get(Protector.class);
        r.onOnboard(
            "welcome-ticket",
            None.class,
            (cx, s) -> {
              if (failOn.get()) {
                return s.fail("WELCOME_FAILED", "The welcome ticket could not be written.");
              }
              String sealed = prot.seal(cx, NOTE, ProtectedValue.of("welcome"));
              try (PreparedStatement ps =
                  s.tx().connection().prepareStatement("INSERT INTO tickets (client_id, id, note) VALUES (?, 1, ?) ON CONFLICT DO NOTHING")) {
                ps.setString(1, cx.client().value());
                ps.setString(2, sealed);
                ps.executeUpdate();
              }
              onboarded.incrementAndGet();
              return s.done(1);
            });
        r.onSuspend(
            "count-suspension",
            None.class,
            (cx, s) -> {
              suspended.incrementAndGet();
              return s.done(0);
            });
        r.onResume(
            "count-return",
            None.class,
            (cx, s) -> {
              resumed.incrementAndGet();
              return s.done(0);
            });
        if (export) {
          r.onExport(
              "tickets",
              None.class,
              (cx, s, files) -> {
                if (failExport.get()) {
                  return s.fail("EXPORT_FAILED", "The tickets could not be exported.");
                }
                long n;
                try (PreparedStatement ps = s.tx().connection().prepareStatement("SELECT count(*) FROM tickets WHERE client_id = ?")) {
                  ps.setString(1, cx.client().value());
                  try (ResultSet rs = ps.executeQuery()) {
                    rs.next();
                    n = rs.getLong(1);
                  }
                }
                files.write("tickets.csv", "text/csv", new ByteArrayInputStream(("tickets\n" + n + "\n").getBytes(StandardCharsets.UTF_8)));
                return s.done(n);
              });
        }
        r.onPurge(
            "tickets",
            None.class,
            (cx, s) -> {
              try (PreparedStatement ps = s.tx().connection().prepareStatement("DELETE FROM tickets WHERE client_id = ?")) {
                ps.setString(1, cx.client().value());
                return s.done(ps.executeUpdate());
              }
            });
      }
    };
  }

  // ---- helpers -------------------------------------------------------------------------------

  static Context operator() {
    return Context.of(ClientId.PLATFORM)
        .withPrincipal(new PrincipalId("usr_operator"))
        .withTier(Context.TIER_ANCHOR)
        .withPermissions(new HashSet<>(List.of(MANAGE)));
  }

  static Context user(ClientId c, String... permissions) {
    return Context.of(c).withPrincipal(new PrincipalId("usr_ann")).withPermissions(new HashSet<>(List.of(permissions)));
  }

  ClientLifecycleTestPlatform platform() {
    ClientLifecycleTestPlatform p = platform;
    assertThat(p).isNotNull();
    return p;
  }

  /** Delivers everything that is due. */
  int run() throws Exception {
    return platform().run();
  }

  void advance(Duration d) {
    at(clock.instant().plus(d));
  }

  /** Sets the clock and makes the partitions a service running then would have. */
  void at(Instant t) {
    clock.set(t);
    app.get(Partitions.class).pass();
  }

  Client state(ClientId c) throws SQLException {
    Optional<Client> row = registry.fresh(c);
    assertThat(row).as("client " + c.value() + " has a row").isPresent();
    return row.get();
  }

  Client wantState(ClientId c, ClientState want) throws SQLException {
    Client row = state(c);
    assertThat(row.state()).as("client %s (failure %s, run %s)", c.value(), row.failureCode(), row.runId()).isEqualTo(want);
    return row;
  }

  /** The last segments of the lifecycle events of a client in the outbox, in order. */
  List<String> events(ClientId c) throws SQLException {
    List<String> out = new ArrayList<>();
    try (Connection conn = dataSource.getConnection();
        PreparedStatement ps =
            conn.prepareStatement(
                "SELECT payload::json->>'type' FROM outbox_messages WHERE type = 'EVENT' AND client_id = ?"
                    + " AND payload::json->>'type' LIKE 'orders:lifecycle:client:%' ORDER BY id")) {
      ps.setString(1, c.value());
      try (ResultSet rs = ps.executeQuery()) {
        while (rs.next()) {
          out.add(rs.getString(1).substring("orders:lifecycle:client:".length()));
        }
      }
    }
    return out;
  }

  long count(String sql, Object... args) throws SQLException {
    try (Connection c = dataSource.getConnection();
        PreparedStatement ps = c.prepareStatement(sql)) {
      for (int i = 0; i < args.length; i++) {
        ps.setObject(i + 1, args[i]);
      }
      try (ResultSet rs = ps.executeQuery()) {
        rs.next();
        return rs.getLong(1);
      }
    }
  }

  void execute(String sql, Object... args) throws SQLException {
    try (Connection c = dataSource.getConnection();
        PreparedStatement ps = c.prepareStatement(sql)) {
      for (int i = 0; i < args.length; i++) {
        ps.setObject(i + 1, args[i]);
      }
      ps.executeUpdate();
    }
  }

  static List<String> list(ObjectStore store, String prefix) {
    Page page = ObjectStoreCapabilities.list(store, ListOptions.under(prefix));
    return page.entries().stream().map(Page.Entry::key).toList();
  }

  @Override
  public void close() {
    app.close();
  }
}
