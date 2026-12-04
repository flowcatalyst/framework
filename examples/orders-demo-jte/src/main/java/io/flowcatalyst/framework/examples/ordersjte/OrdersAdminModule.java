package io.flowcatalyst.framework.examples.ordersjte;

import gg.jte.Content;
import io.flowcatalyst.framework.admin.Admin;
import io.flowcatalyst.framework.admin.AdminRegistry;
import io.flowcatalyst.framework.admin.AdminSection;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.PrincipalId;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.http.ContextResolver;
import io.flowcatalyst.framework.http.RouteOptions;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.ui.UiAssets;
import io.flowcatalyst.framework.ui.admin.AdminPages;
import io.flowcatalyst.framework.ui.kit.Markup;
import java.util.List;
import java.util.Set;

/**
 * The demo's admin area as server-rendered pages: the framework's about and configuration pages and
 * the demo's own section, in the admin shell ({@link AdminPages}). The platform's sections (event
 * types, roles, users, activity, platform config) need the FlowCatalyst module and a service
 * account, which the demo does not have, so their pages are not served here.
 *
 * <p>The demo has no sign-in: its {@link ContextResolver} makes every request one administrator of
 * client {@code demo} holding every admin permission of the application, so the pages can be seen
 * locally. It refuses to start unless {@code APP_ENV} is {@code local} or {@code test}; a real
 * application resolves the {@code Context} from its sign-in (the auth module).
 */
public final class OrdersAdminModule implements Module {

  /** The module id. */
  public static final String ID = "orders-admin";

  /** The demo's application code: its admin permissions are {@code orders:admin:{section}:{action}}. */
  public static final ApplicationCode APPLICATION = new ApplicationCode("orders");

  /** The demo's own admin section, listed beside the framework's pages. */
  static final AdminSection SECTION =
      AdminSection.of("orders", "Orders", AdminSection.PATH_PREFIX + "/orders", APPLICATION.value() + ":admin:orders:view")
          .icon("i-lucide-list")
          .description("How many orders the demo holds, by status.");

  private final UiAssets assets;

  /**
   * A module whose pages reference these assets.
   *
   * @param assets the assets served by {@code UiModule}
   */
  public OrdersAdminModule(UiAssets assets) {
    this.assets = assets;
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    Admin.section(app, SECTION);
    app.provide(ContextResolver.class, lookup -> request -> demoAdministrator());
  }

  /** The one caller of the demo: an administrator of client {@code demo}. */
  static Context demoAdministrator() {
    return Context.of(new ClientId("demo"))
        .withPrincipal(new PrincipalId("usr_demo"))
        .withPermissions(Set.of(APPLICATION.value() + ":admin:*:*"));
  }

  @Override
  public void boot(App app) {
    String environment = app.config().environment();
    if (!List.of("local", "test").contains(environment)) {
      throw new IllegalStateException(
          "the orders demo signs every request in as an administrator; it runs only with APP_ENV local or test, not " + environment);
    }
    AdminPages pages = AdminPages.builder(OrdersUiModule.views(assets), app.get(AdminRegistry.class)).backTo("/orders").build();
    Routes routes = app.get(Routes.class).forModule(ID);
    pages.routes(routes);
    OrderStore store = app.get(OrderStore.class);
    routes.get(SECTION.path(), r -> pages.page(r, SECTION.id(), "Orders", counts(store)), RouteOptions.requiresContext());
  }

  /** The section's content: one line per status. */
  private static Content counts(OrderStore store) {
    return out -> {
      out.writeContent("<ul id=\"orders-admin-counts\" class=\"flex flex-col gap-1 text-sm\">");
      for (String status : Order.STATUSES) {
        int n = store.list(null, status, "created", true, 1, 1).total();
        out.writeContent("<li><span class=\"font-medium\">");
        Markup.text(status).writeTo(out);
        out.writeContent("</span>: " + n + "</li>");
      }
      out.writeContent("</ul>");
    };
  }
}
