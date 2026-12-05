package io.flowcatalyst.framework.flags.admin;

import io.flowcatalyst.framework.admin.Admin;
import io.flowcatalyst.framework.admin.AdminSection;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.flags.Flags;
import io.flowcatalyst.framework.flags.admin.FlagsAdminApi.AdminFlagList;
import io.flowcatalyst.framework.flags.admin.FlagsAdminApi.FlagValue;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.http.openapi.Schema;

/** Linear Declare &rarr; Build entry point for the feature-flags admin section. */
public final class FlagsAdmin {

  public static final String ID = FlagsAdminModule.ID;
  public static final String SECTION_ID = FlagsAdminModule.SECTION_ID;

  private FlagsAdmin() {}

  public static String view(ApplicationCode application) {
    return FlagsAdminModule.view(application);
  }

  public static String manageClient(ApplicationCode application) {
    return FlagsAdminModule.manageClient(application);
  }

  public static String manage(ApplicationCode application) {
    return FlagsAdminModule.manage(application);
  }

  /** Declares the flags admin section (client + operator permissions). */
  public static Declared declare(FwApp app, ApplicationCode application) {
    return declare(app, application, false);
  }

  /** Declares the flags admin section as operators-only. */
  public static Declared declareOperatorsOnly(FwApp app, ApplicationCode application) {
    return declare(app, application, true);
  }

  private static Declared declare(FwApp app, ApplicationCode application, boolean operatorsOnly) {
    FlagsAdminApi.Operations operations =
        new FlagsAdminApi.Operations(
            view(application), manageClient(application), manage(application), operatorsOnly);
    AdminSection sec =
        AdminSection.of(SECTION_ID, "Feature flags", "/admin/flags", view(application))
            .icon("i-lucide-flag")
            .description("Runtime feature flags, kill switches and per-client overrides.")
            .serving(
                operations.list,
                operations.get,
                operations.update,
                operations.setOverride,
                operations.deleteOverride,
                operations.simulate,
                operations.deleteOrphan);
    AdminSection section = operatorsOnly ? sec.operatorsOnly() : sec;
    Declarer d = app.module(ID);
    OpenApi.schema(d, FlagValue.class, Schema.oneOf(Boolean.class, String.class));
    Admin.section(d, section);
    return new Declared(application, operations, section);
  }

  /** Declared flags admin section; call {@link #mount(Routes, Flags)} during build. */
  public static final class Declared {
    private final ApplicationCode application;
    private final FlagsAdminApi.Operations operations;
    private final AdminSection section;

    private Declared(
        ApplicationCode application, FlagsAdminApi.Operations operations, AdminSection section) {
      this.application = application;
      this.operations = operations;
      this.section = section;
    }

    public AdminSection section() {
      return section;
    }

    /** Creates {@link FlagsAdminService} and mounts {@code /api/admin/flags/*} routes. */
    public FlagsAdminService mount(Routes routes, Flags flags) {
      FlagsAdminService svc = new FlagsAdminService(flags, manage(application));
      Routes own = routes.forModule(ID);
      own.bind(operations.list, r -> Outcome.ok(new AdminFlagList(svc.list(r.context()))));
      own.bind(operations.get, r -> Outcome.ok(svc.get(r.context(), r.path(FlagsAdminApi.KEY))));
      own.bind(
          operations.update,
          r -> Outcome.ok(svc.update(r.context(), r.path(FlagsAdminApi.KEY), r.body())));
      own.bind(
          operations.setOverride,
          r ->
              Outcome.ok(
                  svc.setClientOverride(
                      r.context(),
                      r.path(FlagsAdminApi.KEY),
                      r.path(FlagsAdminApi.CLIENT_ID),
                      r.body())));
      own.bind(
          operations.deleteOverride,
          r ->
              Outcome.ok(
                  svc.deleteClientOverride(
                      r.context(), r.path(FlagsAdminApi.KEY), r.path(FlagsAdminApi.CLIENT_ID))));
      own.bind(
          operations.simulate,
          r -> Outcome.ok(svc.simulate(r.context(), r.path(FlagsAdminApi.KEY), r.body())));
      own.bind(
          operations.deleteOrphan,
          r -> {
            svc.deleteOrphan(r.context(), r.path(FlagsAdminApi.KEY));
            return Outcome.noContent();
          });
      return svc;
    }
  }
}
