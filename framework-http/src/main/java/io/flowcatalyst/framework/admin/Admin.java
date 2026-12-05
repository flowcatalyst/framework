package io.flowcatalyst.framework.admin;

import io.flowcatalyst.framework.admin.AdminApi.AdminAbout;
import io.flowcatalyst.framework.admin.AdminApi.AdminCheck;
import io.flowcatalyst.framework.admin.AdminApi.AdminNavigation;
import io.flowcatalyst.framework.admin.AdminApi.AdminSectionView;
import io.flowcatalyst.framework.admin.AdminConfigApi.AdminConfig;
import io.flowcatalyst.framework.admin.AdminConfigApi.AdminConfigSetting;
import io.flowcatalyst.framework.admin.AdminConfigApi.AdminHealth;
import io.flowcatalyst.framework.admin.AdminConfigApi.ConfigState;
import io.flowcatalyst.framework.config.SettingStatus;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Declarations;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.HealthReport;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.http.HttpException;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.TreeSet;
import org.jspecify.annotations.Nullable;

/**
 * The registry of admin sections (admin contract section 2). A module registers its sections in
 * {@code register}, like {@code OpenApi.declare}, so the {@code openapi} command sees them without
 * configuration; registering also declares each section's operations in the OpenAPI document. The
 * handlers are bound in {@code boot} with {@code Routes.bind}.
 *
 * <pre>{@code
 * // register(AppBuilder app)
 * Admin.section(app, AdminSection.of("users", "Users", "/admin/users", "acme:admin:users:view")
 *     .icon("i-lucide-users").serving(LIST_USERS));
 * }</pre>
 */
public final class Admin {

  private Admin() {}

  /**
   * Registers sections and declares their operations.
   *
   * @param app the builder, inside {@code register}
   * @param sections the sections, in navigation order
   */
  public static void section(AppBuilder app, AdminSection... sections) {
    for (AdminSection section : sections) {
      app.contribute(AdminSection.class, section);
      if (!section.operations().isEmpty()) {
        OpenApi.declare(app, section.operations().toArray(Operation<?, ?>[]::new));
      }
    }
  }

  /** Registers sections and declares their operations through a linear {@link Declarer}. */
  public static void section(Declarer declarer, AdminSection... sections) {
    for (AdminSection section : sections) {
      declarer.contribute(AdminSection.class, section);
      if (!section.operations().isEmpty()) {
        OpenApi.declare(declarer, section.operations().toArray(Operation<?, ?>[]::new));
      }
    }
  }

  /**
   * The registered sections.
   *
   * @param lookup the service lookup
   * @return the sections in registration order
   */
  public static List<AdminSection> sections(Lookup lookup) {
    return lookup.contributions(AdminSection.class);
  }

  /** The registered sections, from {@link Boot}. */
  public static List<AdminSection> sections(Boot boot) {
    return boot.contributions(AdminSection.class);
  }

  /** Declares the application's admin area ({@code about} + navigation) for linear assembly. */
  public static Declared declare(
      FwApp app, ApplicationCode application, AdminModule.Option... options) {
    boolean operatorsOnly = Arrays.asList(options).contains(AdminModule.Option.OPERATORS_ONLY);
    String view = AdminModule.consoleView(application);
    AdminApi.Operations operations = new AdminApi.Operations(view, operatorsOnly);
    AdminSection about =
        AdminSection.of("about", "About", "/admin/about", view)
            .icon("i-lucide-info")
            .description("What this application is and whether it is healthy.");
    if (operatorsOnly) {
      about = about.operatorsOnly();
    }
    about = about.serving(operations.navigation, operations.about);
    Declarer declarer = app.module(AdminModule.ID);
    section(declarer, about);
    return new Declared(app, declarer, application, operatorsOnly, operations);
  }

  /** Declared admin area returned by {@link #declare}. */
  public static final class Declared {
    private final FwApp app;
    private final Declarer declarer;
    private final ApplicationCode application;
    private final boolean operatorsOnly;
    private final AdminApi.Operations operations;
    private AdminConfigApi.@Nullable Operations configOps;
    private boolean configShowValues = true;

    private Declared(
        FwApp app,
        Declarer declarer,
        ApplicationCode application,
        boolean operatorsOnly,
        AdminApi.Operations operations) {
      this.app = app;
      this.declarer = declarer;
      this.application = application;
      this.operatorsOnly = operatorsOnly;
      this.operations = operations;
    }

    public boolean operatorsOnly() {
      return operatorsOnly;
    }

    public ApplicationCode application() {
      return application;
    }

    /** Registers additional custom admin sections and declares their operations. */
    public Declared section(AdminSection... sections) {
      Admin.section(declarer, sections);
      return this;
    }

    /** Enables the built-in {@code /admin/config} section showing non-secret values. */
    public Declared config() {
      return config(true);
    }

    /** Enables the built-in {@code /admin/config} section without showing setting values. */
    public Declared configWithoutValues() {
      return config(false);
    }

    private Declared config(boolean showValues) {
      if (configOps != null) {
        throw new IllegalStateException("admin config section is already declared");
      }
      String view = AdminConfigModule.viewPermission(application);
      AdminConfigApi.Operations ops = new AdminConfigApi.Operations(view);
      AdminSection sec =
          AdminSection.of("config", "Configuration", "/admin/config", view)
              .icon("i-lucide-sliders-horizontal")
              .description(
                  "The settings the application runs with, where they came from, and secret status.")
              .serving(ops.list, ops.get);
      Admin.section(app.module(AdminConfigModule.ID), sec);
      this.configOps = ops;
      this.configShowValues = showValues;
      return this;
    }

    /**
     * Validates the entire admin section registry and mounts {@code /api/admin/navigation}, {@code
     * /api/admin/about}, and (if enabled) {@code /api/admin/config/*}.
     */
    public AdminRegistry mount(Boot boot, Routes routes) {
      List<AdminSection> all = Admin.sections(boot);
      List<Problem> problems = Admin.problems(all, application.value(), operatorsOnly);
      if (!problems.isEmpty()) {
        throw new StartupException(problems);
      }
      AdminRegistry registry = new AdminRegistry(all, operatorsOnly);
      Instant startedAt = boot.clock().instant();
      String environment = boot.config().environment();
      Routes own = routes.forModule(AdminModule.ID);

      own.bind(
          operations.navigation,
          r -> {
            List<AdminSectionView> views = new ArrayList<>();
            for (AdminSection s : Admin.visibleTo(registry.sections(), r.context())) {
              views.add(
                  new AdminSectionView(
                      s.id(), s.title(), s.path(), s.permission(), s.icon(), s.description()));
            }
            return Outcome.ok(new AdminNavigation(views));
          });

      own.bind(
          operations.about,
          r -> {
            HealthReport report = boot.health().check();
            List<AdminCheck> checks = AdminApi.checks(report);
            return Outcome.ok(
                new AdminAbout(
                    application.value(),
                    Admin.class.getPackage().getImplementationVersion(),
                    environment,
                    startedAt,
                    report.isReady(),
                    checks));
          });

      AdminConfigApi.Operations cfgOps = this.configOps;
      if (cfgOps != null) {
        boolean values = this.configShowValues;
        Routes cfgRoutes = routes.forModule(AdminConfigModule.ID);
        cfgRoutes.bind(
            cfgOps.list,
            r -> {
              List<SettingStatus> settings = boot.config().statuses();
              ConfigState state = r.query(AdminConfigApi.Operations.STATE);
              Boolean secret = r.query(AdminConfigApi.Operations.SECRET);
              String q = r.query(AdminConfigApi.Operations.Q);
              String needle = q == null ? null : q.toLowerCase(Locale.ROOT);
              List<AdminConfigSetting> shown = new ArrayList<>();
              int set = 0;
              int defaulted = 0;
              int unset = 0;
              for (SettingStatus s : settings) {
                switch (s.state()) {
                  case SET -> set++;
                  case DEFAULT -> defaulted++;
                  case UNSET -> unset++;
                }
                if (state != null && !state.name().equals(s.state().name())) {
                  continue;
                }
                if (secret != null && secret != s.secret()) {
                  continue;
                }
                if (needle != null
                    && !s.key().toLowerCase(Locale.ROOT).contains(needle)
                    && !s.module().toLowerCase(Locale.ROOT).contains(needle)) {
                  continue;
                }
                shown.add(AdminConfigApi.view(s, values));
              }
              HealthReport report = boot.health().check();
              return Outcome.ok(
                  new AdminConfig(
                      boot.config().environment(),
                      shown.size(),
                      set,
                      defaulted,
                      unset,
                      shown,
                      new AdminHealth(report.isReady(), AdminApi.checks(report))));
            });
        cfgRoutes.bind(
            cfgOps.get,
            r -> {
              String key = r.path(AdminConfigApi.Operations.KEY);
              for (SettingStatus s : boot.config().statuses()) {
                if (s.key().equals(key)) {
                  return Outcome.ok(AdminConfigApi.view(s, values));
                }
              }
              throw new HttpException(
                  404, "SETTING_NOT_FOUND", "no setting '" + key + "' is declared");
            });
      }
      return registry;
    }
  }

  /**
   * The registered sections, without starting anything (a test, the {@code openapi} command).
   *
   * @param declarations what modules declared in {@code register}
   * @return the sections in registration order
   */
  public static List<AdminSection> sections(Declarations declarations) {
    return declarations.contributions(AdminSection.class);
  }

  /**
   * The sections a caller may use: those whose permission the context holds (the platform's
   * wildcard rule) and, for an operators-only section, only to a platform operator (tier {@code
   * ANCHOR}). This is layer 2 of the permission model (admin contract section 3).
   *
   * @param sections the registered sections
   * @param context the caller's context
   * @return the permitted sections, in the same order
   */
  public static List<AdminSection> visibleTo(List<AdminSection> sections, Context context) {
    List<AdminSection> out = new ArrayList<>();
    for (AdminSection section : sections) {
      if (section.forOperators() && !context.isPlatformOperator()) {
        continue;
      }
      if (context.hasPermission(section.permission())) {
        out.add(section);
      }
    }
    return List.copyOf(out);
  }

  /**
   * Every permission the sections and their operations require, sorted: what the application
   * declares to the platform (as {@code Definitions.permission}) and grants through a role.
   *
   * @param sections the registered sections
   * @return the permissions
   */
  public static Set<String> permissions(List<AdminSection> sections) {
    Set<String> out = new TreeSet<>();
    for (AdminSection section : sections) {
      out.add(section.permission());
      for (Operation<?, ?> op : section.operations()) {
        String p = op.permission();
        if (p != null) {
          out.add(p);
        }
      }
    }
    return out;
  }

  /**
   * Every permission of the operators-only sections (the section's and each operation's) plus any
   * individual operation declared {@code operatorsOnly()} in a mixed section, sorted.
   *
   * @param sections the registered sections
   * @return the permissions, empty when no section or operation is operators-only
   */
  public static Set<String> operatorsOnlyPermissions(List<AdminSection> sections) {
    Set<String> out = new TreeSet<>();
    for (AdminSection section : sections) {
      if (section.forOperators()) {
        out.add(section.permission());
        for (Operation<?, ?> op : section.operations()) {
          String p = op.permission();
          if (p != null) {
            out.add(p);
          }
        }
        continue;
      }
      for (Operation<?, ?> op : section.operations()) {
        if (op.operatorsOnly()) {
          String p = op.permission();
          if (p != null) {
            out.add(p);
          }
        }
      }
    }
    return out;
  }

  /**
   * The permissions of the operators-only sections that the held permission patterns grant, under
   * the platform's wildcard rule (the one {@link Context#hasPermission} applies: the same number of
   * segments, {@code *} in a held segment matches). A role that client administrators may assign
   * must not grant any of them: a partition holds every client's rows. Held entries that are not
   * permissions match nothing.
   *
   * @param sections the registered sections
   * @param held the permission patterns a role holds, by its definition or through a mapping
   * @return the operators-only permissions granted, sorted
   */
  public static Set<String> operatorsOnlyConflicts(List<AdminSection> sections, java.util.Collection<String> held) {
    Set<String> out = new TreeSet<>();
    if (held.isEmpty()) {
      return out;
    }
    Context holder = Context.of(ClientId.PLATFORM).withPermissions(Set.copyOf(held));
    for (String permission : operatorsOnlyPermissions(sections)) {
      if (holder.hasPermission(permission)) {
        out.add(permission);
      }
    }
    return out;
  }

  /**
   * The problems that need the whole registry (admin contract section 2, rules 2 and 3), for an
   * admin area that is not operators-only.
   *
   * @param sections the registered sections
   * @param applicationCode the application the admin module serves; every permission starts with it
   * @return the problems, empty when the registry is sound
   */
  public static List<Problem> problems(List<AdminSection> sections, String applicationCode) {
    return problems(sections, applicationCode, false);
  }

  /**
   * The problems that need the whole registry (admin contract section 2, rules 2, 3 and 5).
   *
   * @param sections the registered sections
   * @param applicationCode the application the admin module serves; every permission starts with it
   * @param operatorsOnlyArea whether the area was declared operators-only; then every section that
   *     is not operators-only is a problem
   * @return the problems, empty when the registry is sound
   */
  public static List<Problem> problems(List<AdminSection> sections, String applicationCode, boolean operatorsOnlyArea) {
    List<Problem> out = new ArrayList<>();
    Set<String> ids = new HashSet<>();
    Set<String> paths = new HashSet<>();
    for (AdminSection section : sections) {
      if (operatorsOnlyArea && !section.forOperators()) {
        out.add(
            Problem.of(
                "admin",
                "section " + section.id(),
                "admin section '"
                    + section.id()
                    + "' is not operators-only, but the admin area is declared operators-only (AdminModule.Option.OPERATORS_ONLY):"
                    + " every section of it must be"));
      }
      if (!ids.add(section.id())) {
        out.add(Problem.of("admin", "section " + section.id(), "admin section id '" + section.id() + "' is registered twice"));
      }
      if (!paths.add(section.path())) {
        out.add(Problem.of("admin", "path " + section.path(), "admin path '" + section.path() + "' is used by two sections"));
      }
    }
    for (String permission : permissions(sections)) {
      if (!permission.startsWith(applicationCode + ":")) {
        out.add(
            Problem.of(
                "admin",
                "permission " + permission,
                "admin permission '" + permission + "' does not belong to application '" + applicationCode + "'"));
      }
    }
    return out;
  }
}
