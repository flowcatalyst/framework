package io.flowcatalyst.framework.flowcatalyst;

import io.flowcatalyst.framework.admin.Admin;
import io.flowcatalyst.framework.admin.AdminSection;
import io.flowcatalyst.framework.auth.PermissionMapper;
import io.flowcatalyst.framework.clientlifecycle.ClientRegistry;
import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Criticality;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Database;
import io.flowcatalyst.framework.database.MigrationSet;
import io.flowcatalyst.framework.flags.FlagDefinition;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.locks.Locks;
import io.flowcatalyst.framework.longrun.LongRuns;
import java.io.PrintStream;
import java.sql.SQLException;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Linear Declare &rarr; Build entry point for the FlowCatalyst platform integration: client,
 * receivers, definition catalog, definition sync (and the {@code sync} CLI command), outbox backlog
 * health check, and receiver mounting.
 */
public final class FlowCatalyst {

  public static final String ID = FlowCatalystModule.ID;
  public static final String OUTBOX_CHECK = FlowCatalystModule.OUTBOX_CHECK;

  private static final Logger LOG = LoggerFactory.getLogger(FlowCatalyst.class);
  private static final String SYNC_USAGE = "usage: sync [--dry-run]";

  private FlowCatalyst() {}

  /**
   * Declares all {@code flowcatalyst.*} settings, the {@code fw_dispatch_once} migration, and the
   * {@code sync} CLI command.
   */
  public static Declared declare(FwApp app) {
    Declarer d = app.module(ID);
    d.claimComponent("flowcatalyst");
    d.declare(FlowCatalystModule.ENABLED);
    d.declare(FlowCatalystModule.BASE_URL);
    d.declare(FlowCatalystModule.APPLICATION);
    d.declare(FlowCatalystModule.CLIENT_ID);
    d.declare(FlowCatalystModule.CLIENT_SECRET);
    d.declare(FlowCatalystModule.TIMEOUT);
    d.declare(FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL);
    d.declare(FlowCatalystModule.SYNC_ON_BOOT);
    d.declare(FlowCatalystModule.OUTBOX_STALE_AFTER);
    d.declare(FlowCatalystModule.RECEIVERS_ENABLED);
    d.declare(FlowCatalystModule.RECEIVERS_PATH);
    d.declare(FlowCatalystModule.RECEIVERS_SIGNING_SECRET);
    d.declare(FlowCatalystModule.RECEIVERS_BEARER_TOKEN);
    d.declare(FlowCatalystModule.RECEIVERS_DISPATCH_SIGNING_SECRET);
    d.declare(FlowCatalystModule.RECEIVERS_DISPATCH_BEARER_TOKEN);
    d.declare(FlowCatalystModule.RECEIVERS_JOBS_SIGNING_SECRET);
    d.declare(FlowCatalystModule.RECEIVERS_JOBS_BEARER_TOKEN);
    d.declare(FlowCatalystModule.RECEIVERS_REQUIRE_SIGNATURE);
    d.declare(FlowCatalystModule.RECEIVERS_DISPATCH_TIMEOUT);
    d.declare(FlowCatalystModule.RECEIVERS_JOB_TIMEOUT);
    d.declare(FlowCatalystModule.RECEIVERS_JOB_LOCK_LEASE);
    d.declare(FlowCatalystModule.RECEIVERS_COMPLETION_RETRY_DELAY);
    d.declare(FlowCatalystModule.RECEIVERS_ONCE_RETENTION);
    d.declare(FlowCatalystModule.RECEIVERS_ONCE_PURGE_INTERVAL);
    MigrationSet.contribute(d, FlowCatalyst.class, "db/migration/flowcatalyst");
    d.command(SyncCommand.NAME, "Sync application definitions to the FlowCatalyst platform.");
    return new Declared(d);
  }

  /** Starts a linear builder for the FlowCatalyst service. */
  public static Builder builder(Boot boot) {
    return new Builder(boot);
  }

  /** Declaration-phase handle returned by {@link #declare(FwApp)}. */
  public static final class Declared {
    private final Declarer declarer;

    private Declared(Declarer declarer) {
      this.declarer = declarer;
    }

    public Declarer declarer() {
      return declarer;
    }

    /** Convenience accessor for declaring platform definitions on this module. */
    public Definitions definitions() {
      return Definitions.in(declarer);
    }
  }

  /** Built FlowCatalyst platform integration returned by {@link Builder#build()}. */
  public static final class Service {
    private final Boot boot;
    private final PlatformClient client;
    private final Receivers receivers;
    private final DefinitionCatalog catalog;
    private final DefinitionSync sync;

    private Service(
        Boot boot,
        PlatformClient client,
        Receivers receivers,
        DefinitionCatalog catalog,
        DefinitionSync sync) {
      this.boot = boot;
      this.client = client;
      this.receivers = receivers;
      this.catalog = catalog;
      this.sync = sync;
    }

    public PlatformClient client() {
      return client;
    }

    public Receivers receivers() {
      return receivers;
    }

    public DefinitionCatalog catalog() {
      return catalog;
    }

    public DefinitionSync sync() {
      return sync;
    }

    /** Connects {@link LongRuns} to the platform's {@code long-runs} dispatch receiver. */
    public Service serveLongRuns(LongRuns runs) {
      LongRunReceiverModule.mount(boot, client, receivers, runs);
      return this;
    }

    /** Connects {@link ClientRegistry} to the platform's {@code client-lifecycle} dispatch receiver. */
    public Service serveClientLifecycle(ClientRegistry registry) {
      ClientLifecycleReceiverModule.mount(boot, client, receivers, registry);
      return this;
    }

    /** Registers a mail-outcomes handler on {@code endpoint}. */
    public Service serveMailOutcomes(String endpoint, MailOutcomes.Handler handler) {
      MailOutcomes.mount(receivers, endpoint, handler);
      return this;
    }
  }

  /** Linear builder for {@link Service}. */
  public static final class Builder {
    private final Boot boot;
    private @Nullable Database database;
    private @Nullable Routes routes;
    private @Nullable Locks locks;
    private AdminDefinitions.Options adminRole = AdminDefinitions.Options.DEFAULTS;
    private @Nullable PermissionMapper permissionMapping;

    private Builder(Boot boot) {
      this.boot = boot;
    }

    public Builder database(@Nullable Database database) {
      this.database = database;
      return this;
    }

    public Builder routes(@Nullable Routes routes) {
      this.routes = routes;
      return this;
    }

    public Builder locks(@Nullable Locks locks) {
      this.locks = locks;
      return this;
    }

    public Builder permissionMapping(@Nullable PermissionMapper mapping) {
      this.permissionMapping = mapping;
      return this;
    }

    public Builder adminRoleName(String name) {
      this.adminRole =
          new AdminDefinitions.Options(name, adminRole.displayName(), adminRole.withoutRole());
      return this;
    }

    public Builder adminRoleDisplayName(String text) {
      this.adminRole =
          new AdminDefinitions.Options(adminRole.roleName(), text, adminRole.withoutRole());
      return this;
    }

    public Builder withoutAdminRole() {
      this.adminRole =
          new AdminDefinitions.Options(adminRole.roleName(), adminRole.displayName(), true);
      return this;
    }

    public Service build() {
      Config config = boot.config();
      Receivers receivers =
          new Receivers(
              config.find(FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL).orElse(null),
              config.get(FlowCatalystModule.RECEIVERS_PATH));
      PlatformClient client = FlowCatalystModule.buildClient(config);
      List<AdminSection> sections = Admin.sections(boot);
      OperatorsOnlyGuard guard = OperatorsOnlyGuard.of(sections, permissionMapping);
      DefinitionCatalog catalog = buildCatalog(boot, config, client, guard, sections, adminRole);
      DefinitionSync sync =
          new DefinitionSync(
              client,
              catalog,
              () ->
                  new JobTargets(
                      config.find(FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL).orElse(null),
                      config.get(FlowCatalystModule.RECEIVERS_ENABLED),
                      receivers.hasJobHandlers(),
                      config.get(FlowCatalystModule.RECEIVERS_PATH)),
              guard,
              boot.contributions(FlagDefinition.class),
              boot.contributions(PlatformMetering.MeterDefinition.class),
              boot.contributions(PlatformMail.MailTypeDefinition.class),
              boot.contributions(PlatformResources.ResourceSource.class),
              config);

      boot.command(
          new Boot.BootCommand() {
            @Override
            public String name() {
              return SyncCommand.NAME;
            }

            @Override
            public String description() {
              return "Sync application definitions to the FlowCatalyst platform.";
            }

            @Override
            public int run(List<String> args, PrintStream out) {
              DefinitionSync.Mode mode = DefinitionSync.Mode.APPLY;
              for (String arg : args) {
                if ("--dry-run".equals(arg)) {
                  mode = DefinitionSync.Mode.DRY_RUN;
                } else {
                  out.println("unknown argument: " + arg);
                  out.println(SYNC_USAGE);
                  return 2;
                }
              }
              if (!client.isEnabled()) {
                out.println("flowcatalyst is disabled (flowcatalyst.enabled=false); nothing to sync");
                return 2;
              }
              try {
                SyncReport report = sync.run(mode);
                report.describe().forEach(out::println);
                out.println(
                    mode == DefinitionSync.Mode.DRY_RUN
                        ? "dry run: nothing was sent"
                        : "sync complete");
                return 0;
              } catch (SyncException e) {
                e.report().describe().forEach(out::println);
                out.println("sync failed");
                return 1;
              }
            }
          });

      if (!client.isEnabled()) {
        LOG.info("flowcatalyst is disabled (flowcatalyst.enabled=false)");
        boot.onStarted(ID, () -> ReceiverMount.open(boot, client, receivers, locks));
        return new Service(boot, client, receivers, catalog, sync);
      }

      boot.health()
          .add(
              ID,
              () -> {
                client.verifyCredentials();
                if (receivers.isReady()
                    && (receivers.hasDispatchHandlers() || receivers.hasJobHandlers())) {
                  client.servicePrincipal();
                }
              },
              Criticality.INFORMATIONAL);
      addOutboxCheck(boot, database);
      ScheduledJobRunner runner = ReceiverMount.mount(boot, client, receivers, routes, locks);
      OncePurge purge = ReceiverMount.startOncePurge(boot, database, locks);
      Thread.ofVirtual()
          .name("flowcatalyst-first-token")
          .start(
              () -> {
                try {
                  client.verifyCredentials();
                  LOG.info("flowcatalyst: platform reachable, credentials accepted");
                } catch (RuntimeException e) {
                  LOG.warn(
                      "flowcatalyst: platform not usable at start-up ({}); the application continues"
                          + " and the '{}' health check reports it",
                      e.getMessage(),
                      ID);
                }
              });

      boot.onStarted(
          ID,
          () -> {
            ReceiverMount.open(boot, client, receivers, locks);
            if (!config.get(FlowCatalystModule.SYNC_ON_BOOT)) {
              return;
            }
            try {
              sync.run(DefinitionSync.Mode.APPLY);
            } catch (SyncException e) {
              LOG.error(
                  "flowcatalyst: sync on boot failed; the application continues. {}",
                  e.getMessage());
            } catch (RuntimeException e) {
              LOG.error("flowcatalyst: sync on boot failed; the application continues", e);
            }
          });
      boot.onShutdown(
          ID,
          () -> {
            if (purge != null) {
              purge.stop(boot.shutdownDrain());
            }
            if (runner != null) {
              runner.stop(boot.shutdownDrain());
            }
          });

      return new Service(boot, client, receivers, catalog, sync);
    }

    private static DefinitionCatalog buildCatalog(
        Boot boot,
        Config config,
        PlatformClient client,
        OperatorsOnlyGuard guard,
        List<AdminSection> sections,
        AdminDefinitions.Options adminRole) {
      List<Definitions.Contribution> contributions =
          new ArrayList<>(boot.contributions(Definitions.Contribution.class));
      contributions.addAll(
          AdminDefinitions.contributions(sections, List.copyOf(contributions), adminRole));
      List<Problem> guarded = new ArrayList<>(AdminDefinitions.problems(adminRole));
      guarded.addAll(guard.problems(contributions));
      if (adminRole.withoutRole() && !sections.isEmpty()) {
        String warning = guard.consoleViewWarning(contributions);
        if (warning != null) {
          LOG.warn(warning);
        }
      }
      if (!client.isEnabled()) {
        if (!guarded.isEmpty()) {
          throw new StartupException(guarded);
        }
        return DefinitionCatalog.empty();
      }
      String appCode = client.application().value();
      for (ApplicationEventType t : boot.contributions(ApplicationEventType.class)) {
        Definition.EventType def = t.definition(appCode);
        boolean already = false;
        for (Definitions.Contribution c : contributions) {
          already |= c.definition() instanceof Definition.EventType e && e.code().equals(def.code());
        }
        if (!already) {
          contributions.add(new Definitions.Contribution(t.module(), def));
        }
      }
      String receiversPath = config.get(FlowCatalystModule.RECEIVERS_PATH);
      contributions.addAll(MailOutcomes.subscriptions(boot, receiversPath));
      for (ApplicationSubscription s : boot.contributions(ApplicationSubscription.class)) {
        contributions.add(new Definitions.Contribution(s.module(), s.definition(receiversPath)));
      }
      List<Problem> problems = new ArrayList<>();
      List<PlatformMail.MailTypeDefinition> mailTypes =
          boot.contributions(PlatformMail.MailTypeDefinition.class);
      if (!mailTypes.isEmpty()) {
        problems.addAll(PlatformMail.problems(mailTypes, appCode));
      }
      DefinitionCatalog catalog = null;
      try {
        catalog =
            DefinitionCatalog.build(
                contributions,
                client.application(),
                config.find(FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL).isPresent());
      } catch (StartupException e) {
        problems.addAll(e.problems());
      }
      problems.addAll(guarded);
      if (!problems.isEmpty() || catalog == null) {
        throw new StartupException(problems);
      }
      return catalog;
    }

    private static void addOutboxCheck(Boot boot, @Nullable Database db) {
      Duration staleAfter = boot.config().get(FlowCatalystModule.OUTBOX_STALE_AFTER);
      if (staleAfter.isZero() || staleAfter.isNegative()) {
        throw new StartupException(
            List.of(Problem.of(ID, FlowCatalystModule.OUTBOX_STALE_AFTER.key(), "must be positive")));
      }
      if (db == null) {
        LOG.debug("flowcatalyst: no database instance, so no '{}' health check", OUTBOX_CHECK);
        return;
      }
      boolean present;
      try {
        present = db.tableExists(OutboxHealthCheck.TABLE);
      } catch (SQLException e) {
        LOG.warn(
            "flowcatalyst: could not look for table {} in database instance '{}': {}",
            OutboxHealthCheck.TABLE,
            db.name(),
            e.getMessage());
        present = true;
      }
      if (!present) {
        LOG.info(
            "flowcatalyst: database instance '{}' has no {} table, so no '{}' health check",
            db.name(),
            OutboxHealthCheck.TABLE,
            OUTBOX_CHECK);
        return;
      }
      boot.health()
          .add(
              OUTBOX_CHECK,
              new OutboxHealthCheck(db, staleAfter, boot.clock()),
              Criticality.INFORMATIONAL);
    }
  }
}
