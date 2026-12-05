package io.flowcatalyst.framework.flags.admin;

import io.flowcatalyst.framework.admin.Admin;
import io.flowcatalyst.framework.admin.AdminSection;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.flags.Flags;
import io.flowcatalyst.framework.flags.admin.FlagsAdminApi.AdminFlagList;
import io.flowcatalyst.framework.flags.admin.FlagsAdminApi.FlagValue;
import io.flowcatalyst.framework.http.NoBody;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.http.openapi.Schema;

/**
 * Headless feature-flags admin module (flags contract section 7): registers section {@code flags}
 * at {@code /admin/flags} with two-tier permissions ({@code view}, {@code manage-client}, and
 * operators-only {@code manage}), binds `/api/admin/flags/*` operations, and provides
 * {@link FlagsAdminService} for server-rendered pages.
 */
public final class FlagsAdminModule implements Module {

  public static final String ID = "admin-flags";
  public static final String SECTION_ID = "flags";

  private final ApplicationCode application;
  private final FlagsAdminApi.Operations operations;
  private final AdminSection section;

  private FlagsAdminModule(ApplicationCode application, boolean operatorsOnly) {
    this.application = application;
    this.operations =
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
    this.section = operatorsOnly ? sec.operatorsOnly() : sec;
  }

  public static FlagsAdminModule of(ApplicationCode application) {
    return new FlagsAdminModule(application, false);
  }

  public static FlagsAdminModule operatorsOnly(ApplicationCode application) {
    return new FlagsAdminModule(application, true);
  }

  public static String view(ApplicationCode application) {
    return application.value() + ":admin:flags:view";
  }

  public static String manageClient(ApplicationCode application) {
    return application.value() + ":admin:flags:manage-client";
  }

  public static String manage(ApplicationCode application) {
    return application.value() + ":admin:flags:manage";
  }

  public static AdminSection section(ApplicationCode application) {
    return new FlagsAdminModule(application, false).section;
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    OpenApi.schema(app, FlagValue.class, Schema.oneOf(Boolean.class, String.class));
    Admin.section(app, section);
    app.provide(FlagsAdminService.class, lookup -> new FlagsAdminService(lookup.get(Flags.class), manage(application)));
  }

  @Override
  public void boot(App app) {
    FlagsAdminService svc = app.get(FlagsAdminService.class);
    Routes routes = app.get(Routes.class).forModule(ID);

    routes.bind(operations.list, r -> Outcome.ok(new AdminFlagList(svc.list(r.context()))));
    routes.bind(operations.get, r -> Outcome.ok(svc.get(r.context(), r.path(FlagsAdminApi.KEY))));
    routes.bind(operations.update, r -> Outcome.ok(svc.update(r.context(), r.path(FlagsAdminApi.KEY), r.body())));
    routes.bind(
        operations.setOverride,
        r -> Outcome.ok(svc.setClientOverride(r.context(), r.path(FlagsAdminApi.KEY), r.path(FlagsAdminApi.CLIENT_ID), r.body())));
    routes.bind(
        operations.deleteOverride,
        r -> Outcome.ok(svc.deleteClientOverride(r.context(), r.path(FlagsAdminApi.KEY), r.path(FlagsAdminApi.CLIENT_ID))));
    routes.bind(operations.simulate, r -> Outcome.ok(svc.simulate(r.context(), r.path(FlagsAdminApi.KEY), r.body())));
    routes.bind(
        operations.deleteOrphan,
        r -> {
          svc.deleteOrphan(r.context(), r.path(FlagsAdminApi.KEY));
          return Outcome.noContent();
        });
  }
}
