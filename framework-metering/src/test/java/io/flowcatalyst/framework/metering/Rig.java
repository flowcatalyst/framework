package io.flowcatalyst.framework.metering;

import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.PrincipalId;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.database.DatabaseModule;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.database.PostgresFixture;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.metrics.MetricsSnapshot;
import io.flowcatalyst.framework.usecase.AggregateId;
import io.flowcatalyst.framework.usecase.Authorize;
import io.flowcatalyst.framework.usecase.ConflictPolicy;
import io.flowcatalyst.framework.usecase.Decision;
import io.flowcatalyst.framework.usecase.DomainEvent;
import io.flowcatalyst.framework.usecase.EventMetadata;
import io.flowcatalyst.framework.usecase.EventType;
import io.flowcatalyst.framework.usecase.Events;
import io.flowcatalyst.framework.usecase.OutboxModule;
import io.flowcatalyst.framework.usecase.Plan;
import io.flowcatalyst.framework.usecase.UseCase;
import io.flowcatalyst.framework.usecase.UseCaseModule;
import io.flowcatalyst.framework.usecase.UseCaseResult;
import io.flowcatalyst.framework.usecase.UseCases;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.time.InstantSource;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.BiFunction;
import javax.sql.DataSource;

/** One application with the metering module over a PostgreSQL of the test class's. */
final class Rig implements AutoCloseable {

  static final Instant NOW = Instant.parse("2026-12-04T10:15:30.120Z");
  static final Instant MONTH_END = Instant.parse("2027-01-01T00:00:00Z");

  static final Meter DISPATCHED =
      new Meter("orders:fulfilment:shipment:dispatched", "count", "Shipments dispatched", "One per shipment handed to a carrier.");
  static final Meter RENDERED = new Meter("orders:documents:document:pages-rendered", "pages", "Pages rendered", "");

  static final EventType SHIPMENT_DISPATCHED = new EventType("orders", "fulfilment", "shipment", "dispatched");

  record ShipmentId(String value) implements AggregateId {}

  record Dispatched(EventMetadata metadata, String shipmentId) implements DomainEvent {}

  final AtomicReference<Instant> now;
  final App app;
  final Meters meters;
  final DataSource dataSource;
  final UseCases useCases;
  final Events events;
  final Context cx = Context.of(new ClientId("acme")).withPrincipal(new PrincipalId("usr_1"));

  Rig(App app, AtomicReference<Instant> now) {
    this.app = app;
    this.now = now;
    this.meters = app.get(Meters.class);
    this.dataSource = app.get(Databases.class).defaultInstance().dataSource();
    this.useCases = app.get(UseCases.class);
    this.events = app.get(Events.class);
  }

  /** Starts an application; the module built from {@code module}. */
  static Rig start(PostgresFixture pg, Path dir, Map<String, String> env, MeteringModule module) throws IOException {
    AtomicReference<Instant> now = new AtomicReference<>(NOW);
    return start(pg, dir, env, module, now);
  }

  static Rig start(PostgresFixture pg, Path dir, Map<String, String> env, MeteringModule module, AtomicReference<Instant> now)
      throws IOException {
    return new Rig(builder(pg, dir, env, module, () -> now.get()).start(), now);
  }

  static AppBuilder builder(PostgresFixture pg, Path dir, Map<String, String> env, MeteringModule module, InstantSource clock)
      throws IOException {
    Files.writeString(
        dir.resolve("application.yaml"),
        """
        database:
          instances:
            main: { url: %s, username: %s, password: %s }
        """
            .formatted(pg.jdbcUrl(), pg.username(), pg.password()));
    Map<String, String> all = new HashMap<>(Map.of("APP_ENV", "test"));
    all.putAll(env);
    return App.builder()
        .name("orders")
        .configDirectory(dir)
        .environment(all)
        .instantSource(clock)
        .module(new DatabaseModule())
        .module(new OutboxModule())
        .module(new UseCaseModule())
        .module(module);
  }

  static MeteringModule module(MeteringTestPlatform platform) {
    return MeteringModule.builder().meter(DISPATCHED).meter(RENDERED).platform(platform.factory()).build();
  }

  Dispatched dispatched(Context c, String id) {
    return new Dispatched(events.metadata(c, SHIPMENT_DISPATCHED, new ShipmentId(id)), id);
  }

  /** Runs a use case whose plan {@code plan} makes from the context and the shipment id. */
  UseCaseResult<Dispatched> run(Context c, String id, BiFunction<Context, String, Decision<Dispatched>> plan) {
    UseCase<String, Dispatched> uc =
        UseCase.named("dispatch-shipment", String.class, Dispatched.class)
            .authorize(Authorize.PUBLIC)
            .conflict(ConflictPolicy.retry(3, Duration.ofMillis(1)))
            .execute(plan::apply);
    return useCases.run(uc, c, id);
  }

  /** Records {@code quantity} on {@code meter} for shipment {@code id}, with the reference {@code ref-{id}}. */
  UseCaseResult<Dispatched> record(Meter meter, String id, long quantity) {
    return run(cx, id, (c, s) -> Plan.emit(dispatched(c, s)).andStep(meters.record(c, meter, quantity, "ref-" + s)));
  }

  /** The value of one series of the application's metrics; 0 when there is none. */
  double metric(String name, String... labels) {
    MetricsSnapshot snapshot = app.get(Metrics.class).snapshot();
    for (MetricsSnapshot.Family f : snapshot.families()) {
      if (!f.name().equals(name)) {
        continue;
      }
      for (MetricsSnapshot.Sample s : f.samples()) {
        if (s.labelValues().equals(List.of(labels))) {
          return s.value();
        }
      }
    }
    return 0;
  }

  @Override
  public void close() {
    app.close();
  }
}
