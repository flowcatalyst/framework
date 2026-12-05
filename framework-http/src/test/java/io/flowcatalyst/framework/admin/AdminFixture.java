package io.flowcatalyst.framework.admin;

import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.PrincipalId;
import io.flowcatalyst.framework.core.AppOptions;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Running;
import io.flowcatalyst.framework.http.ContextResolver;
import io.flowcatalyst.framework.http.HttpException;
import io.flowcatalyst.framework.http.NoBody;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.TestClient;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.http.openapi.SecurityScheme;
import java.nio.file.Path;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

/** An application with the admin area and one data section ("things"), served in process. */
final class AdminFixture {

  static final ApplicationCode APP = new ApplicationCode("acme");
  static final String CONSOLE = "acme:admin:console:view";
  static final String THINGS_VIEW = "acme:admin:things:view";
  static final String USERS_VIEW = "acme:admin:users:view";

  record ThingList(List<String> things) {}

  record Services(Routes routes, ContextResolver resolver, AdminRegistry registry) {
    TestClient client() {
      return TestClient.of(routes, resolver);
    }
  }

  static final Operation<NoBody, ThingList> LIST_THINGS =
      Operation.get("/api/admin/things", ThingList.class)
          .id("listAdminThings")
          .tag("admin")
          .permission(THINGS_VIEW)
          .build();

  static final AdminSection THINGS =
      AdminSection.of("things", "Things", "/admin/things", THINGS_VIEW).icon("i-lucide-box").serving(LIST_THINGS);
  static final AdminSection USERS = AdminSection.of("users", "Users", "/admin/users", USERS_VIEW).description("Who may sign in.");

  private AdminFixture() {}

  /** A context from the X-Perms header (401 without it) and the X-Tier header (none without it). */
  static ContextResolver resolver() {
    return request -> {
      String perms = request.header("X-Perms");
      if (perms == null) {
        throw new HttpException(401, "UNAUTHENTICATED", "sign in");
      }
      Context context =
          Context.of(new ClientId("acme"))
              .withPrincipal(new PrincipalId("usr_1"))
              .withPermissions(perms.isEmpty() ? Set.of() : Set.of(perms.split(",")));
      String tier = request.header("X-Tier");
      return tier == null || tier.isEmpty() ? context : context.withTier(tier);
    };
  }

  static final class Setup {
    private final FwApp app;
    private final Admin.Declared admin;
    private final List<AdminSection> extraSections = new ArrayList<>();

    private Setup(Map<String, String> environment, AdminModule.Option... options) {
      this.app =
          FwApp.create(
              "acme",
              AppOptions.builder()
                  .configDirectory(Path.of("no-such-config"))
                  .environment(environment)
                  .instantSource(() -> Instant.parse("2026-10-16T08:00:00Z"))
                  .build());
      Declarer http = app.module("http");
      OpenApi.info(http, "acme", "1");
      OpenApi.securityScheme(http, "session", SecurityScheme.cookie("__Host-fw_session"));
      this.admin = Admin.declare(app, APP, options);
    }

    Setup sections(AdminSection... sections) {
      Declarer things = app.module("things");
      Admin.section(things, sections);
      extraSections.addAll(List.of(sections));
      return this;
    }

    Setup config() {
      admin.config();
      return this;
    }

    Setup configWithoutValues() {
      admin.configWithoutValues();
      return this;
    }

    Setup declare(String moduleId, Consumer<Declarer> fn) {
      fn.accept(app.module(moduleId));
      return this;
    }

    FwApp app() {
      return app;
    }

    Running<Services> start() {
      return app.start(
          boot -> {
            Routes routes = new Routes();
            routes.declare(OpenApi.operations(boot));
            AdminRegistry registry = admin.mount(boot, routes);
            for (AdminSection s : extraSections) {
              if (s.operations().contains(LIST_THINGS)) {
                routes
                    .forModule("things")
                    .bind(LIST_THINGS, r -> Outcome.ok(new ThingList(List.of("a", "b"))));
              }
            }
            return new Services(routes, resolver(), registry);
          });
    }
  }

  static Setup setup() {
    return new Setup(Map.of("APP_ENV", "test"));
  }

  static Setup setup(Map<String, String> environment) {
    return new Setup(environment);
  }

  /** The same application with the admin area declared for platform operators only. */
  static Setup areaSetup() {
    return new Setup(Map.of("APP_ENV", "test"), AdminModule.Option.OPERATORS_ONLY);
  }

  static Running<Services> start(AdminSection... sections) {
    Setup s = setup();
    if (sections.length > 0) {
      s.sections(sections);
    }
    return s.start();
  }

  static TestClient client(Running<Services> app) {
    return app.services().client();
  }
}
