package io.flowcatalyst.framework.flags;

import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Criticality;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.trace.Tracer;
import java.time.Duration;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Feature-flags module (flags contract sections 2 and 5). Declares code-defined flags, wires a
 * driver ({@code memory}, {@code database}, {@code redis}, or {@code platform}), registers an
 * informational health check, and starts/stops the background refresh loop with the application.
 *
 * <p>The module declares one flag of its own after the application's, {@link
 * Flags#TRACING_CAPTURE}, and gives it to the application's tracer: where the framework places a
 * {@code Context} beside a span, a client the flag is on for has its trace kept. The gauges {@code
 * fw_tracing_capture_clients} and {@code fw_tracing_capture_all} say what it is on for (tracing
 * contract, section 7).
 */
public final class FlagsModule implements Module {

  public static final String ID = "flags";

  private static final Logger LOG = LoggerFactory.getLogger(FlagsModule.class);

  /** Cold-start error handling policy (owner ruling 2026-12-01: default USE_DEFAULTS_AND_RETRY). */
  public enum BootErrorPolicy {
    USE_DEFAULTS_AND_RETRY,
    FAIL_BOOT
  }

  /** Driver result pairing a SnapshotSource, optional FlagManager, and driver name. */
  public record Driver(SnapshotSource source, @Nullable FlagManager manager, String name) {}

  /** Factory building a Driver from Lookup and code-declared definitions. */
  @FunctionalInterface
  public interface DriverFactory {
    Driver create(Lookup lookup, List<FlagDefinition> definitions);
  }

  /** Memory driver factory backed by a fresh {@link FakeFlags} instance (for tests). */
  public static DriverFactory memory() {
    return memory(null);
  }

  /** Memory driver factory backed by a FakeFlags instance. */
  public static DriverFactory memory(@Nullable FakeFlags fake) {
    return (lookup, defs) -> {
      FakeFlags f = fake != null ? fake : new FakeFlags(lookup.get(InstantSource.class));
      f.syncDefinitions(defs);
      return new Driver(f, f, "memory");
    };
  }

  private final List<FlagDefinition> definitions;
  private final DriverFactory driverFactory;
  private final Duration pollInterval;
  private final Duration staleThreshold;
  private final BootErrorPolicy bootErrorPolicy;

  private FlagsModule(
      List<FlagDefinition> definitions,
      DriverFactory driverFactory,
      Duration pollInterval,
      Duration staleThreshold,
      BootErrorPolicy bootErrorPolicy) {
    this.definitions = List.copyOf(definitions);
    this.driverFactory = driverFactory;
    this.pollInterval = pollInterval;
    this.staleThreshold = staleThreshold;
    this.bootErrorPolicy = bootErrorPolicy;
  }

  public static Builder builder() {
    return new Builder();
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("flags");
    for (FlagDefinition def : definitions) {
      app.contribute(FlagDefinition.class, def);
    }
    app.provide(
        Flags.class,
        lookup -> {
          Driver drv = driverFactory.create(lookup, definitions);
          InstantSource clock = lookup.get(InstantSource.class);
          Metrics metrics = lookup.get(Metrics.class);
          Flags flags =
              new Flags(
                  definitions,
                  drv.source(),
                  drv.manager(),
                  drv.name(),
                  clock,
                  metrics,
                  pollInterval,
                  staleThreshold);
          try {
            flags.refresh();
          } catch (RuntimeException e) {
            if (bootErrorPolicy == BootErrorPolicy.FAIL_BOOT) {
              throw e;
            }
            LOG.warn("feature flags cold-start refresh failed (driver={}); serving code defaults", drv.name(), e);
          }
          return flags;
        });
  }

  @Override
  public void boot(App app) {
    Flags flags = app.get(Flags.class);
    app.health().add(ID, flags::healthCheck, Criticality.INFORMATIONAL);
    // the capture switch: the tracer asks it for each piece of work, from memory
    app.get(Tracer.class).captureWhen(flags::capturing);
    Metrics metrics = app.get(Metrics.class);
    metrics.gauge(
        "fw_tracing_capture_clients",
        "Clients the tracing-capture flag is switched on for by a client override.",
        flags::captureClients);
    metrics.gauge(
        "fw_tracing_capture_all",
        "1 when the tracing-capture flag is on for every client, else 0.",
        () -> flags.captureAll() ? 1 : 0);
  }

  @Override
  public void started(App app) {
    app.get(Flags.class).start();
  }

  @Override
  public void shutdown(App app) {
    app.get(Flags.class).close();
  }

  /** Fluent builder for {@link FlagsModule}. */
  public static final class Builder {
    private final List<FlagDefinition> definitions = new ArrayList<>();
    private final Set<String> keys = new LinkedHashSet<>();
    private @Nullable DriverFactory driverFactory;
    private Duration pollInterval = Flags.DEFAULT_POLL_INTERVAL;
    private Duration staleThreshold = Flags.DEFAULT_STALE_THRESHOLD;
    private BootErrorPolicy bootErrorPolicy = BootErrorPolicy.USE_DEFAULTS_AND_RETRY;

    public Builder flag(BoolFlag flag) {
      return flag(flag.definition());
    }

    public Builder flag(EnumFlag<?> flag) {
      return flag(flag.definition());
    }

    public Builder flag(FlagDefinition def) {
      if (def.key().equals(Flags.TRACING_CAPTURE.key())) {
        throw new IllegalArgumentException(
            "flags: '"
                + def.key()
                + "' is the framework's own flag, declared by the flags module; an application does not declare it");
      }
      if (!keys.add(def.key())) {
        throw new IllegalArgumentException("flags: duplicate flag key '" + def.key() + "'");
      }
      definitions.add(def);
      return this;
    }

    public Builder driver(DriverFactory factory) {
      this.driverFactory = factory;
      return this;
    }

    public Builder pollInterval(Duration interval) {
      this.pollInterval = interval;
      return this;
    }

    public Builder staleThreshold(Duration threshold) {
      this.staleThreshold = threshold;
      return this;
    }

    public Builder bootErrorPolicy(BootErrorPolicy policy) {
      this.bootErrorPolicy = policy;
      return this;
    }

    public FlagsModule build() {
      if (driverFactory == null) {
        throw new IllegalStateException(
            "flags: missing driver; call .driver(...) (for example DatabaseFlags.driver(), PlatformFlags.driver(), or FlagsModule.memory() in tests)");
      }
      // the framework's own flag comes after the application's
      List<FlagDefinition> all = new ArrayList<>(definitions);
      all.add(Flags.TRACING_CAPTURE.definition());
      return new FlagsModule(all, driverFactory, pollInterval, staleThreshold, bootErrorPolicy);
    }
  }
}
