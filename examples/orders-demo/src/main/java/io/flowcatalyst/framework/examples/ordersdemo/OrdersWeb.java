package io.flowcatalyst.framework.examples.ordersdemo;

import io.flowcatalyst.framework.admin.AdminConfigModule;
import io.flowcatalyst.framework.admin.AdminModule;
import io.flowcatalyst.framework.auth.AuthModule;
import io.flowcatalyst.framework.auth.LoginFailureHandler;
import io.flowcatalyst.framework.auth.PermissionMapper;
import io.flowcatalyst.framework.auth.database.AuthDatabaseModule;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Launch;
import io.flowcatalyst.framework.flowcatalyst.FlowCatalystModule;
import io.flowcatalyst.framework.flowcatalyst.PlatformActivityAdminModule;
import io.flowcatalyst.framework.flowcatalyst.PlatformAdminModule;
import io.flowcatalyst.framework.flowcatalyst.PlatformUsersAdminModule;
import io.flowcatalyst.framework.http.jetty.JettyHttpModule;
import io.flowcatalyst.framework.http.ratelimit.KeyResolvers;
import io.flowcatalyst.framework.http.ratelimit.MemoryRateLimiter;
import io.flowcatalyst.framework.http.ratelimit.RateLimit;
import io.flowcatalyst.framework.http.ratelimit.RateLimitPolicy;
import io.flowcatalyst.framework.mcp.McpModule;
import io.flowcatalyst.framework.mcp.McpTool;
import java.time.Duration;
import java.util.Map;
import java.util.Set;
import java.util.function.UnaryOperator;

/**
 * The orders demo as a web application: the write path of {@link OrdersDemo}, the HTTP server,
 * sessions and login against the platform, the typed orders API and the single-page application
 * built from {@code ui/apps/orders} ({@link OrdersSpaModule}), and the orders operations as tools for
 * agents ({@link #agents()}). {@code java -jar ... openapi --out web/openapi.json} writes its
 * OpenAPI document, and {@code mcp-tools --out web/mcp-tools.json} its tool list, without a
 * database or configuration.
 */
public final class OrdersWeb {

  /** The application code. */
  static final ApplicationCode APPLICATION = new ApplicationCode("orders-demo");

  private OrdersWeb() {}

  /**
   * The application's modules.
   *
   * @return a builder, not started
   */
  public static AppBuilder builder() {
    return builder(auth -> auth);
  }

  /**
   * The application's modules, with the auth module's builder adjusted (the end-to-end launcher
   * switches the sign-in rate limit off: one test run signs in far more than 20 times a minute from
   * one address).
   *
   * @param customise changes to the auth module's builder
   * @return a builder, not started
   */
  public static AppBuilder builder(UnaryOperator<AuthModule.Builder> customise) {
    return withoutAdmin(customise)
        // The admin area (M4d): the skeleton's navigation and about, and the demo's own section.
        .module(AdminModule.of(APPLICATION))
        // M4e: the application's event types, roles, users and invitations, and events and dispatch
        // jobs as the platform holds them (through the application's service account), and its
        // configuration and secret status.
        .module(new FlowCatalystModule())
        .module(PlatformAdminModule.of(APPLICATION))
        .module(PlatformUsersAdminModule.of(APPLICATION))
        .module(PlatformActivityAdminModule.of(APPLICATION))
        .module(AdminConfigModule.of(APPLICATION))
        .module(new OrdersAdminModule());
  }

  /**
   * The web application without its admin area: the orders and the sessions only. This is the
   * document of the shared vector {@code conformance/openapi/orders-demo.json} (the orders-only
   * application the other frameworks build).
   *
   * @return a builder, not started
   */
  public static AppBuilder withoutAdmin() {
    return withoutAdmin(auth -> auth);
  }

  private static AppBuilder withoutAdmin(UnaryOperator<AuthModule.Builder> customise) {
    return OrdersDemo.builder()
        .module(new JettyHttpModule())
        .module(new AuthDatabaseModule())
        .module(
            customise
                .apply(AuthModule.builder())
                .application(APPLICATION)
                .postLogoutRedirect("/signed-out")
                // A failed sign-in lands on the SPA's page for it, not on the JSON envelope.
                .loginFailure(LoginFailureHandler.redirectTo("/sign-in-failed"))
                .permissions(
                    PermissionMapper.scopes()
                        .and(
                            PermissionMapper.byRole(
                                Map.of(
                                    "orders-demo:clerk", Set.of(OrdersApi.READ, OrdersApi.MANAGE),
                                    "orders-demo:viewer", Set.of(OrdersApi.READ),
                                    // the administrator: the whole admin area (admin contract section 3)
                                    "orders-demo:admin", Set.of("orders-demo:admin:*:*"),
                                    // an auditor looks, and changes nothing: the admin area, users, invitations,
                                    // events and dispatch jobs, read-only
                                    "orders-demo:auditor",
                                        Set.of(
                                            "orders-demo:admin:console:view",
                                            "orders-demo:admin:users:view",
                                            "orders-demo:admin:activity:view")))))
                .build())
        .module(new OrdersApiModule())
        .module(agents())
        .module(new OrdersSpaModule());
  }

  /**
   * The orders operations an agent may use as MCP tools (MCP contract). Each is the HTTP operation
   * itself, with its permission: an agent whose role grants {@code orders:order:read} sees the two
   * reading tools and no other. The descriptions are written for a model. {@code mcp.enabled}
   * turns the endpoint on; an agent gets 120 requests a minute, counted per principal.
   *
   * @return the module
   */
  static McpModule agents() {
    return McpModule.builder(APPLICATION)
        .instructions(
            "orders-demo holds a client's orders. An order has a customer, lines and a status, OPEN or CANCELLED; "
                + "only an open order can change. Amounts are in cents.")
        .tools(
            McpTool.of(
                OrdersApi.LIST,
                "list_orders",
                "List the client's orders as summaries, in the order they were placed, optionally only those with one status. "
                    + "When the answer has a nextCursor, pass it as after to read the next page."),
            McpTool.of(OrdersApi.GET, "get_order", "Read one order with its lines and its total, by the order's id."),
            McpTool.of(
                    OrdersApi.PLACE,
                    "place_order",
                    "Place a new, empty order for a customer. Returns the order; add its lines with add_order_line.")
                .writes(),
            McpTool.of(
                    OrdersApi.ADD_LINE,
                    "add_order_line",
                    "Add a line to an open order: a SKU, a quantity and a unit price in cents. Returns the order with its new total.")
                .writes(),
            McpTool.of(
                    OrdersApi.CANCEL,
                    "cancel_order",
                    "Cancel an open order, with a reason. A cancelled order cannot be opened again.")
                .destructive())
        .limit(
            RateLimit.by(
                    MemoryRateLimiter.create("mcp", new RateLimitPolicy(120, Duration.ofMinutes(1), 30)),
                    KeyResolvers.principal())
                .build())
        .build();
  }

  /**
   * Serves the application, or runs a command ({@code openapi}, {@code mcp-tools}).
   *
   * @param args the program arguments
   */
  public static void main(String[] args) {
    switch (builder().shutdownHook(true).launch(args)) {
      case Launch.Ran ran -> System.exit(ran.exitCode());
      case Launch.Started started -> { }
    }
  }
}
