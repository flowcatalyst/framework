package io.flowcatalyst.framework.flowcatalyst;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Secret;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Database;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.locks.Locks;
import io.flowcatalyst.framework.trace.Tracer;
import java.sql.SQLException;
import java.time.Duration;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/** Mounts the receiver routes in {@code boot} and checks the registrations in {@code started}. */
final class ReceiverMount {

  private static final Logger LOG = LoggerFactory.getLogger(ReceiverMount.class);

  /** Literal segments only: the prefix is not a pattern. */
  private static final Pattern PATH = Pattern.compile("(/[A-Za-z0-9._~-]+)+");

  private ReceiverMount() {}

  /**
   * Mounts {@code {path}/dispatch} and {@code {path}/scheduled-jobs} when an HTTP module provides
   * {@link Routes}. Handlers may be registered after this (they are looked up per request);
   * deliveries are answered 503 until {@link #open} has checked them.
   *
   * @return the scheduled-job runner, for the module to stop at shutdown; null when nothing was
   *     mounted
   */
  static @Nullable ScheduledJobRunner mount(App app, PlatformClient client) {
    return mount(
        app.config(),
        app.get(InstantSource.class),
        app.get(Tracer.class),
        client,
        app.get(Receivers.class),
        app.find(Routes.class).orElse(null),
        app.find(Locks.class).orElse(null));
  }

  static @Nullable ScheduledJobRunner mount(
      Boot boot,
      PlatformClient client,
      Receivers receivers,
      @Nullable Routes routes,
      @Nullable Locks locks) {
    return mount(
        boot.config(), boot.clock(), boot.tracer(), client, receivers, routes, locks);
  }

  private static @Nullable ScheduledJobRunner mount(
      Config config,
      InstantSource clock,
      Tracer tracer,
      PlatformClient client,
      Receivers receivers,
      @Nullable Routes routes,
      @Nullable Locks locks) {
    if (!config.get(FlowCatalystModule.RECEIVERS_ENABLED)) {
      LOG.info(
          "flowcatalyst: {} is false, so the receiver routes are not mounted",
          FlowCatalystModule.RECEIVERS_ENABLED.key());
      return null;
    }
    List<Problem> problems = new ArrayList<>();
    String prefix = config.get(FlowCatalystModule.RECEIVERS_PATH);
    if (!PATH.matcher(prefix).matches()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_PATH.key(),
              "must be a path of literal segments starting with '/' and without a trailing '/'"));
    }
    Duration dispatchTimeout = config.get(FlowCatalystModule.RECEIVERS_DISPATCH_TIMEOUT);
    if (dispatchTimeout.isZero() || dispatchTimeout.isNegative()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_DISPATCH_TIMEOUT.key(),
              "must be positive"));
    }
    Duration jobTimeout = config.get(FlowCatalystModule.RECEIVERS_JOB_TIMEOUT);
    if (jobTimeout.isZero() || jobTimeout.isNegative()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID, FlowCatalystModule.RECEIVERS_JOB_TIMEOUT.key(), "must be positive"));
    }
    Duration lease = config.get(FlowCatalystModule.RECEIVERS_JOB_LOCK_LEASE);
    if (lease.compareTo(Duration.ofSeconds(1)) < 0 || lease.compareTo(Duration.ofHours(24)) > 0) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_JOB_LOCK_LEASE.key(),
              "must be from 1s to 24h"));
    }
    Duration retryDelay = config.get(FlowCatalystModule.RECEIVERS_COMPLETION_RETRY_DELAY);
    if (retryDelay.isNegative() || retryDelay.compareTo(Duration.ofMinutes(1)) > 0) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_COMPLETION_RETRY_DELAY.key(),
              "must be from 0 to 1m"));
    }
    Duration retention = config.get(FlowCatalystModule.RECEIVERS_ONCE_RETENTION);
    if (retention.isZero() || retention.isNegative()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_ONCE_RETENTION.key(),
              "must be positive"));
    }
    Duration purgeInterval = config.get(FlowCatalystModule.RECEIVERS_ONCE_PURGE_INTERVAL);
    if (purgeInterval.isZero() || purgeInterval.isNegative()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_ONCE_PURGE_INTERVAL.key(),
              "must be positive"));
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    if (routes == null) {
      LOG.debug("flowcatalyst: no HTTP module, so no receivers are mounted");
      return null;
    }
    boolean requireSignature = config.get(FlowCatalystModule.RECEIVERS_REQUIRE_SIGNATURE);
    if (!requireSignature) {
      LOG.warn(
          "flowcatalyst: {} is false: unsigned deliveries to {} are accepted. Anyone who can reach"
              + " these routes can run your handlers.",
          FlowCatalystModule.RECEIVERS_REQUIRE_SIGNATURE.key(),
          prefix);
    }
    ReceiverGate dispatchGate =
        new ReceiverGate(
            effective(
                config,
                FlowCatalystModule.RECEIVERS_DISPATCH_SIGNING_SECRET,
                FlowCatalystModule.RECEIVERS_SIGNING_SECRET),
            effective(
                config,
                FlowCatalystModule.RECEIVERS_DISPATCH_BEARER_TOKEN,
                FlowCatalystModule.RECEIVERS_BEARER_TOKEN),
            requireSignature,
            clock);
    ReceiverGate jobsGate =
        new ReceiverGate(
            effective(
                config,
                FlowCatalystModule.RECEIVERS_JOBS_SIGNING_SECRET,
                FlowCatalystModule.RECEIVERS_SIGNING_SECRET),
            effective(
                config,
                FlowCatalystModule.RECEIVERS_JOBS_BEARER_TOKEN,
                FlowCatalystModule.RECEIVERS_BEARER_TOKEN),
            requireSignature,
            clock);
    Routes own = routes.forModule(FlowCatalystModule.ID);
    String dispatch = prefix + "/dispatch";
    own.post(
        dispatch,
        new DispatchReceiver(
            receivers, dispatchGate, client.application(), client::servicePrincipal, dispatchTimeout, dispatch));
    own.post(
        dispatch + "/{endpoint}",
        new DispatchReceiver(
            receivers,
            dispatchGate,
            client.application(),
            client::servicePrincipal,
            dispatchTimeout,
            dispatch,
            true));
    ScheduledJobRunner runner =
        new ScheduledJobRunner(
            client,
            client.application(),
            locks,
            jobTimeout,
            lease,
            retryDelay,
            tracer);
    String jobs = prefix + "/scheduled-jobs";
    own.post(
        jobs, new ScheduledJobReceiver(receivers, jobsGate, runner, client, client::servicePrincipal, jobs));
    receivers.markMounted();
    return runner;
  }

  /**
   * Starts the background purge of old {@code fw_dispatch_once} rows when the default database has
   * that table (the module's migration creates it whenever the database module is listed).
   *
   * @return the running purge, for the module to stop at shutdown; null when there is no table
   */
  static @Nullable OncePurge startOncePurge(App app) {
    Optional<Databases> databases = app.find(Databases.class);
    Database db =
        databases.isEmpty() || databases.get().names().isEmpty()
            ? null
            : databases.get().defaultInstance();
    return startOncePurge(
        app.config(), app.get(InstantSource.class), db, app.find(Locks.class).orElse(null));
  }

  static @Nullable OncePurge startOncePurge(
      Boot boot, @Nullable Database db, @Nullable Locks locks) {
    return startOncePurge(boot.config(), boot.clock(), db, locks);
  }

  private static @Nullable OncePurge startOncePurge(
      Config config, InstantSource clock, @Nullable Database db, @Nullable Locks locks) {
    if (db == null) {
      return null;
    }
    try {
      if (!db.tableExists(OncePurge.TABLE)) {
        LOG.info("flowcatalyst: no {} table in '{}', so no purge task", OncePurge.TABLE, db.name());
        return null;
      }
    } catch (SQLException e) {
      LOG.warn("flowcatalyst: could not look for table {}: {}; no purge task", OncePurge.TABLE, e.getMessage());
      return null;
    }
    OncePurge purge =
        new OncePurge(
            db,
            locks,
            config.get(FlowCatalystModule.RECEIVERS_ONCE_RETENTION),
            config.get(FlowCatalystModule.RECEIVERS_ONCE_PURGE_INTERVAL),
            clock);
    purge.start();
    return purge;
  }

  /**
   * Closes registration, checks it, and opens the receivers to deliveries.
   *
   * @throws StartupException when handlers are registered but cannot be served safely
   */
  static void open(App app, PlatformClient client) {
    open(app.config(), client, app.get(Receivers.class), app.find(Locks.class).orElse(null));
  }

  static void open(Boot boot, PlatformClient client, Receivers receivers, @Nullable Locks locks) {
    open(boot.config(), client, receivers, locks);
  }

  private static void open(
      Config config, PlatformClient client, Receivers receivers, @Nullable Locks locks) {
    receivers.seal();
    boolean jobs = receivers.hasJobHandlers();
    boolean any = receivers.hasDispatchHandlers() || jobs;
    if (!client.isEnabled()) {
      if (any) {
        LOG.warn("flowcatalyst: receivers are registered but the module is disabled; nothing is mounted");
      }
      return;
    }
    List<Problem> problems = new ArrayList<>();
    if (!config.get(FlowCatalystModule.RECEIVERS_ENABLED)) {
      if (any) {
        LOG.warn(
            "flowcatalyst: handlers are registered (dispatch {}, scheduled jobs {}) but {} is false;"
                + " nothing is mounted, so the platform cannot deliver to them",
            receivers.dispatchPatterns().stream().sorted().toList(),
            receivers.jobCodes().stream().sorted().toList(),
            FlowCatalystModule.RECEIVERS_ENABLED.key());
      }
      return;
    }
    if (any && !receivers.isMounted()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              null,
              "receivers are registered but no HTTP module provides Routes to mount them on"));
    }
    if (config.get(FlowCatalystModule.RECEIVERS_REQUIRE_SIGNATURE)) {
      if (receivers.hasDispatchHandlers()
          && effective(
                  config,
                  FlowCatalystModule.RECEIVERS_DISPATCH_SIGNING_SECRET,
                  FlowCatalystModule.RECEIVERS_SIGNING_SECRET)
              == null) {
        problems.add(missingSecret(FlowCatalystModule.RECEIVERS_DISPATCH_SIGNING_SECRET, "dispatch"));
      }
      if (jobs
          && effective(
                  config,
                  FlowCatalystModule.RECEIVERS_JOBS_SIGNING_SECRET,
                  FlowCatalystModule.RECEIVERS_SIGNING_SECRET)
              == null) {
        problems.add(missingSecret(FlowCatalystModule.RECEIVERS_JOBS_SIGNING_SECRET, "scheduled-job"));
      }
    }
    if (!receivers.exclusiveJobCodes().isEmpty() && !hasDefaultLockInstance(locks)) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              null,
              "scheduled-job handlers "
                  + receivers.exclusiveJobCodes().stream().sorted().toList()
                  + " need the overlap lock, but no lock store is given: list"
                  + " LocksModule.builder().store(...) with a default store (DatabaseLockStores or"
                  + " RedisLockStores across replicas), or register them with"
                  + " JobOptions.alwaysConcurrent()"));
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    if (receivers.hasDispatchHandlers()) {
      LOG.info(
          "flowcatalyst: dispatch handlers for {}",
          receivers.dispatchPatterns().stream().sorted().toList());
    }
    if (jobs) {
      LOG.info("flowcatalyst: scheduled-job handlers for {}", receivers.jobCodes().stream().sorted().toList());
    }
    receivers.markReady();
    if (any) {
      reportServicePrincipal(client);
    }
  }

  /**
   * Resolves the service principal once in the background and logs it (contract section 4b), so a
   * token that names none is visible at start-up, not only on the first delivery. Never blocks or
   * fails start-up: deliveries resolve it again and answer 503 while it is missing.
   */
  private static void reportServicePrincipal(PlatformClient client) {
    Thread.ofVirtual()
        .name("flowcatalyst-service-principal")
        .start(
            () -> {
              try {
                LOG.info("flowcatalyst: receiver handlers run as service principal {}", client.servicePrincipal());
              } catch (RuntimeException e) {
                LOG.warn(
                    "flowcatalyst: cannot run receiver handlers yet: {}; deliveries are answered 503"
                        + " until the platform token names the application's service principal",
                    e.getMessage());
              }
            });
  }

  private static Problem missingSecret(Setting<Secret> own, String receiver) {
    return Problem.of(
        FlowCatalystModule.ID,
        own.key(),
        "required while "
            + receiver
            + " handlers are registered and "
            + FlowCatalystModule.RECEIVERS_REQUIRE_SIGNATURE.key()
            + " is true (or set the shared "
            + FlowCatalystModule.RECEIVERS_SIGNING_SECRET.key()
            + ")");
  }

  /** A receiver's own non-blank secret, else the shared non-blank one, else null. */
  private static @Nullable Secret effective(Config config, Setting<Secret> own, Setting<Secret> shared) {
    Secret mine = nonBlank(config.find(own));
    return mine != null ? mine : nonBlank(config.find(shared));
  }

  private static boolean hasDefaultLockInstance(@Nullable Locks locks) {
    if (locks == null) {
      return false;
    }
    try {
      locks.defaultInstance();
      return true;
    } catch (IllegalStateException e) {
      return false;
    }
  }

  private static @Nullable Secret nonBlank(Optional<Secret> secret) {
    return secret.filter(s -> !s.reveal().isBlank()).orElse(null);
  }
}
