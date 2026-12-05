package io.flowcatalyst.framework.mcp;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.config.SettingStatus;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.DeclarationCommand;
import io.flowcatalyst.framework.core.Declarations;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.MonotonicClock;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.Provider;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.http.openapi.OpenApiDocument;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.pipeline.Middleware;
import java.io.PrintStream;
import java.net.URI;
import java.net.URISyntaxException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Objects;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;

/**
 * Serves some of the application's typed operations as tools of the Model Context Protocol (MCP
 * contract, {@code docs/contracts/mcp.md}), so that an agent can list and call them. Module id
 * {@code mcp}.
 *
 * <p>A tool is a typed operation the application already has, named as a tool in code ({@link
 * McpTool}). A tool call runs the operation's own route in process ({@code OperationCalls}): the
 * same permission check, validation, route middleware, handler, use case and audit row as the HTTP
 * call. The tool's schema is the operation's, taken from the OpenAPI document. The agent signs in
 * through the platform; the endpoint accepts only a bearer token issued for it (RFC 8707: its
 * {@code aud} is the canonical {@code mcp.public-url}, {@link ResourceUris}) and gives no tool to a
 * caller without the tool's permission. With the platform, {@link Builder#sync} declares the endpoint
 * as the application's resource.
 *
 * <pre>{@code
 * .module(McpModule.builder(new ApplicationCode("orders-demo"))
 *     .instructions("orders-demo holds a client's orders. ...")
 *     .tools(
 *         McpTool.of(OrdersApi.LIST, "list_orders", "List the client's orders. ..."),
 *         McpTool.of(OrdersApi.PLACE, "place_order", "Place a new, empty order for a customer. ...").writes())
 *     .limit(RateLimit.by(MemoryRateLimiter.create("mcp", new RateLimitPolicy(120, Duration.ofMinutes(1), 30)),
 *         KeyResolvers.principal()).build())
 *     .build())
 * }</pre>
 *
 * <p>The endpoint is off unless {@code mcp.enabled} is true; its tools are checked all the same. It
 * keeps no state between requests and serves the protocol revisions 2026-07-28, 2025-11-25,
 * 2025-06-18 and 2025-03-26 itself: no MCP SDK. The declaration-phase command {@code mcp-tools
 * [--out <file>]} prints every tool as {@code tools/list} answers a caller holding every permission.
 */
public final class McpModule implements Module {

  /** The module id; it claims the configuration component {@code mcp}. */
  public static final String ID = "mcp";

  private static final String HTTPS_ONLY = "must be https (http is allowed only when APP_ENV is local or test)";
  private static final Pattern LITERAL_PATH = Pattern.compile("(/[A-Za-z0-9._~-]+)+");

  /** {@code mcp.enabled}: serve the endpoint. Off, its routes do not exist. */
  public static final Setting<Boolean> ENABLED =
      Setting.bool("mcp.enabled").withDefault(false).describedAs("Serve the application's tools to agents over MCP.");

  /** {@code mcp.path}: where the endpoint is served. */
  public static final Setting<String> PATH =
      Setting.string("mcp.path")
          .withDefault("/mcp")
          .describedAs("Path of the MCP endpoint: literal segments, no trailing slash.")
          .checked(p -> LITERAL_PATH.matcher(p).matches() ? null : "must be literal segments such as /mcp");

  /** {@code mcp.public-url}: the endpoint's public URL; defaults to {@code auth.public-base-url} and the path. */
  public static final Setting<String> PUBLIC_URL =
      Setting.string("mcp.public-url")
          .describedAs("The MCP endpoint's public URL; defaults to auth.public-base-url followed by mcp.path.");

  /** {@code mcp.authorization-server}: the platform's base URL; defaults to {@code auth.issuer}. */
  public static final Setting<String> AUTHORIZATION_SERVER =
      Setting.string("mcp.authorization-server")
          .describedAs("The FlowCatalyst platform's base URL, where an agent signs in; defaults to auth.issuer.");

  /**
   * {@code mcp.accept-issuer-audience}: the transition of MCP contract section 4.4. True, the
   * endpoint also accepts a token whose audience is the platform's issuer, as an agent held before
   * the platform issued tokens for a resource (RFC 8707). Off by default; removed in the release
   * after next, so an agent's service account must ask for a token with {@code resource} set to the
   * endpoint's URL.
   */
  public static final Setting<Boolean> ACCEPT_ISSUER_AUDIENCE =
      Setting.bool("mcp.accept-issuer-audience")
          .withDefault(false)
          .describedAs(
              "Transition, for one release: the MCP endpoint also accepts a token issued for the platform (audience the issuer), "
                  + "not for the endpoint. Removed in the release after next.");

  /** {@code mcp.allowed-origins}: origins a browser-based client may call from. */
  public static final Setting<List<String>> ALLOWED_ORIGINS =
      Setting.stringList("mcp.allowed-origins")
          .withDefault(List.of())
          .describedAs(
              "Origins (scheme://host[:port]) a browser-based MCP client may call from; a request with any other Origin is refused.")
          .checked(McpModule::checkOrigins);

  /** {@code mcp.max-result-bytes}: the largest tool result returned. */
  public static final Setting<Long> MAX_RESULT_BYTES =
      Setting.longValue("mcp.max-result-bytes")
          .withDefault(262_144L)
          .describedAs("Largest tool result returned, in bytes.")
          .checked(Setting.between(1024L, 4_194_304L));

  private final ApplicationCode application;
  private final List<McpTool> tools;
  private final String instructions;
  private final String version;
  private final @Nullable Provider<? extends Middleware<Request, Response>> limit;
  private final @Nullable Sync sync;

  private McpModule(Builder b) {
    this.application = b.application;
    this.tools = List.copyOf(b.tools);
    this.instructions = b.instructions;
    this.version = b.version;
    this.limit = b.limit;
    this.sync = b.sync;
  }

  /**
   * Declares the endpoint to the platform as the application's protected resource (contract section
   * 4.5): called once in {@link #register}. The flowcatalyst module's {@code
   * PlatformResources.sync()} is the one implementation; it adds the resource to the definition sync.
   */
  @FunctionalInterface
  public interface Sync {

    /**
     * Declares the endpoint.
     *
     * @param app the application being built
     * @param application the application's code, as given to {@link McpModule#builder}
     */
    void declare(AppBuilder app, ApplicationCode application);
  }

  /** What the definition sync declares for the endpoint: {@link Off}, {@link Resource} or {@link Invalid}. */
  public sealed interface ProtectedResource permits Off, Resource, Invalid {}

  /** The endpoint is disabled ({@code mcp.enabled} false): nothing is declared. */
  public record Off() implements ProtectedResource {}

  /**
   * The endpoint as the platform registers it (the platform's MCP authorization specification,
   * section 2.1).
   *
   * @param uri the canonical {@code mcp.public-url}, which a resource token carries as {@code aud}
   * @param name {@code "{application} tools"}, shown to a person approving an agent
   */
  public record Resource(String uri, String name) implements ProtectedResource {}

  /**
   * The public URL is missing or not acceptable as a resource: the start-up problem the endpoint
   * reports.
   *
   * @param problem what is wrong, naming the setting
   */
  public record Invalid(String problem) implements ProtectedResource {}

  /**
   * The endpoint as the definition sync declares it: the canonical {@code mcp.public-url} (or its
   * default from {@code auth.public-base-url}) and {@code "{application} tools"}, while {@code
   * mcp.enabled} is true.
   *
   * @param config the configuration
   * @param application the application's code
   * @return {@link Off}, {@link Resource} or {@link Invalid}
   */
  public static ProtectedResource protectedResource(Config config, ApplicationCode application) {
    if (!config.get(ENABLED)) {
      return new Off();
    }
    return switch (resource(config)) {
      case ResourceUris.Accepted a -> new Resource(a.uri(), application.value() + " tools");
      case ResourceUris.Refused r -> new Invalid(PUBLIC_URL.key() + " " + r.reason());
    };
  }

  /**
   * The endpoint's canonical URI (contract section 4.4), from {@code mcp.public-url} or its default;
   * refused with the problem when the URL is missing or not acceptable.
   */
  private static ResourceUris.Canonical resource(Config config) {
    String publicUrl = settingOr(config, PUBLIC_URL, "auth.public-base-url", config.get(PATH));
    boolean local = config.environment().equals("local") || config.environment().equals("test");
    if (publicUrl.isEmpty()) {
      return new ResourceUris.Refused("is required when mcp.enabled is true");
    }
    // the canonical form decides; the messages of checkUrl (Go's checkURL) are kept where they apply,
    // since java.net.URI refuses some URIs Go's url.Parse takes
    return switch (ResourceUris.canonical(publicUrl)) {
      case ResourceUris.Accepted a when a.uri().startsWith("http:") && !local ->
          new ResourceUris.Refused(HTTPS_ONLY);
      case ResourceUris.Accepted a -> a;
      case ResourceUris.Refused r ->
          switch (r.reason()) {
            case "has a query", "has a fragment", "has user information" ->
                new ResourceUris.Refused("must carry no user, query or fragment");
            case "is not an absolute URI with a host", "must use https" ->
                new ResourceUris.Refused("must be an absolute http or https URL");
            default ->
                r.reason().startsWith("must use https") && !local
                    ? new ResourceUris.Refused(HTTPS_ONLY)
                    : new ResourceUris.Refused(
                        "is not acceptable as a resource the platform can issue tokens for: it " + r.reason());
          };
    };
  }

  /**
   * Starts a module definition.
   *
   * @param application the application's code: the first segment of the endpoint's permission
   *     {@code {application}:admin:mcp:call}, and the server's name an agent is told
   * @return the builder
   */
  public static Builder builder(ApplicationCode application) {
    return new Builder(application);
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("mcp");
    app.declare(ENABLED);
    app.declare(PATH);
    app.declare(PUBLIC_URL);
    app.declare(AUTHORIZATION_SERVER);
    app.declare(ACCEPT_ISSUER_AUDIENCE);
    app.declare(ALLOWED_ORIGINS);
    app.declare(MAX_RESULT_BYTES);
    // java -jar app.jar mcp-tools [--out web/mcp-tools.json]: the tools, after register only
    app.contribute(Declared.class, new Declared(tools));
    app.command(new ToolsCommand());
    app.provide(Endpoint.class, this::endpoint);
    Sync s = sync;
    if (s != null) {
      s.declare(app, application);
    }
  }

  @Override
  public void boot(App app) {
    Endpoint e = app.get(Endpoint.class);
    McpEndpoint served = e.served();
    if (served != null) {
      served.mount(app.get(Routes.class).forModule(ID));
    }
  }

  /** The endpoint when {@code mcp.enabled} is true; null when it is off. */
  private record Endpoint(@Nullable McpEndpoint served) {}

  /** The tools checked against what the modules declared. */
  private static ToolSpecs.Compiled compiled(
      List<McpTool> tools, List<Operation<?, ?>> declared, OpenApiDocument doc) {
    return switch (doc) {
      case OpenApiDocument.Written w -> ToolSpecs.compile(tools, declared, w.json(), List.of());
      case OpenApiDocument.Refused r -> ToolSpecs.compile(tools, declared, null, r.problems());
    };
  }

  private Endpoint endpoint(Lookup lookup) throws Exception {
    List<Problem> problems = new ArrayList<>();
    ToolSpecs.Compiled compiled = compiled(tools, OpenApi.operations(lookup), OpenApi.operationsDocument(lookup));
    for (String p : compiled.problems()) {
      problems.add(Problem.of(ID, "tools", p));
    }
    Config config = lookup.get(Config.class);
    if (!config.get(ENABLED)) {
      // the tools are checked all the same: a mistake is found where the endpoint is off
      if (!problems.isEmpty()) {
        throw new StartupException(problems);
      }
      return new Endpoint(null);
    }
    Provider<? extends Middleware<Request, Response>> limitProvider = limit;
    if (limitProvider == null) {
      problems.add(Problem.of(ID, "limit", "the MCP endpoint needs a rate limit (McpModule.Builder.limit)"));
    }
    String path = config.get(PATH);
    boolean local = config.environment().equals("local") || config.environment().equals("test");
    String resource = "";
    switch (resource(config)) {
      case ResourceUris.Accepted a -> resource = a.uri();
      case ResourceUris.Refused r -> problems.add(Problem.of(ID, PUBLIC_URL.key(), r.reason()));
    }
    String issuer = settingOr(config, AUTHORIZATION_SERVER, "auth.issuer", "");
    String issuerProblem = checkUrl(issuer, local);
    if (issuerProblem != null) {
      problems.add(Problem.of(ID, AUTHORIZATION_SERVER.key(), issuerProblem));
    }
    if (!problems.isEmpty() || limitProvider == null) {
      throw new StartupException(problems);
    }
    Middleware<Request, Response> middleware = limitProvider.create(lookup);
    if (middleware == null) {
      throw new IllegalStateException("the MCP endpoint's limit provider returned null");
    }
    McpEndpoint.Settings settings =
        new McpEndpoint.Settings(
            application,
            path,
            resource,
            config.get(ACCEPT_ISSUER_AUDIENCE) ? ACCEPT_ISSUER_AUDIENCE.key() : "",
            issuer,
            config.get(ALLOWED_ORIGINS),
            config.get(MAX_RESULT_BYTES),
            instructions,
            version);
    return new Endpoint(
        new McpEndpoint(
            settings,
            compiled.specs(),
            middleware,
            lookup.get(Metrics.class),
            lookup.get(MonotonicClock.class)));
  }

  /**
   * The setting's value, or the value of another module's setting followed by {@code suffix}, or
   * "". The other module's setting is read by its key from what the configuration reports, so that
   * this module does not depend on the auth module.
   */
  private static String settingOr(Config config, Setting<String> own, String fallbackKey, String suffix) {
    String v = config.find(own).orElse("");
    if (!v.isBlank()) {
      return v;
    }
    for (SettingStatus s : config.statuses()) {
      String value = s.value();
      if (s.key().equals(fallbackKey) && value != null && !value.isEmpty()) {
        return (value.endsWith("/") ? value.substring(0, value.length() - 1) : value) + suffix;
      }
    }
    return "";
  }

  /** What is wrong with an absolute http(s) URL, null when nothing is. */
  static @Nullable String checkUrl(String raw, boolean local) {
    if (raw.isEmpty()) {
      return "is required when mcp.enabled is true";
    }
    URI u;
    try {
      u = new URI(raw);
    } catch (URISyntaxException e) {
      return "must be an absolute http or https URL";
    }
    String scheme = u.getScheme();
    if (scheme == null || u.getHost() == null || !(scheme.equals("http") || scheme.equals("https"))) {
      return "must be an absolute http or https URL";
    }
    if (scheme.equals("http") && !local) {
      return HTTPS_ONLY;
    }
    if (u.getRawUserInfo() != null || u.getRawQuery() != null || u.getRawFragment() != null) {
      return "must carry no user, query or fragment";
    }
    return null;
  }

  private static @Nullable String checkOrigins(List<String> origins) {
    for (String o : origins) {
      String problem = "'" + o + "' is not an origin: scheme://host[:port], nothing after it";
      URI u;
      try {
        u = new URI(o);
      } catch (URISyntaxException e) {
        return problem;
      }
      String scheme = u.getScheme();
      if (scheme == null
          || !(scheme.equals("http") || scheme.equals("https"))
          || u.getRawAuthority() == null
          || u.getHost() == null
          || !o.equals(scheme + "://" + u.getRawAuthority())) {
        return problem;
      }
    }
    return null;
  }

  /** {@code mcp-tools [--out <file>]}: the tools after {@code register} only (contract section 7). */
  private static final class ToolsCommand implements DeclarationCommand {

    @Override
    public String name() {
      return "mcp-tools";
    }

    @Override
    public int run(Declarations declarations, List<String> args, PrintStream out) throws Exception {
      Path file = null;
      if (args.size() == 2 && args.getFirst().equals("--out")) {
        file = Path.of(args.get(1));
      } else if (!args.isEmpty()) {
        out.println("usage: mcp-tools [--out <file>]");
        return 2;
      }
      ToolSpecs.Compiled compiled = compiled(declarations);
      if (!compiled.problems().isEmpty()) {
        out.println("mcp-tools: the tools cannot be listed (" + compiled.problems().size() + " problems)");
        for (String p : compiled.problems()) {
          out.println("  - " + p);
        }
        return 1;
      }
      String json = ToolSpecs.document(compiled.specs());
      if (file == null) {
        out.print(json);
        return 0;
      }
      Path parent = file.toAbsolutePath().getParent();
      if (parent != null) {
        Files.createDirectories(parent);
      }
      Files.writeString(file, json, StandardCharsets.UTF_8);
      out.println("mcp-tools: wrote " + file);
      return 0;
    }
  }

  /**
   * The tools the module was built with, contributed in {@code register} so that the {@code
   * mcp-tools} command and {@link McpTesting} find them in the declarations.
   *
   * @param tools the tools, in the order declared
   */
  record Declared(List<McpTool> tools) {}

  /**
   * The tools of an application checked against what its modules declared, from the declarations
   * alone (no configuration, no service).
   *
   * @param declarations what the modules declared
   * @return the compiled tools, or the problems
   */
  static ToolSpecs.Compiled compiled(Declarations declarations) {
    List<Declared> declared = declarations.contributions(Declared.class);
    if (declared.isEmpty()) {
      return new ToolSpecs.Compiled(List.of(), List.of("no McpModule is registered"));
    }
    return compiled(declared.getFirst().tools(), OpenApi.operations(declarations), OpenApi.operationsDocument(declarations));
  }

  /** Builds an {@link McpModule}. */
  public static final class Builder {

    private final ApplicationCode application;
    private final List<McpTool> tools = new ArrayList<>();
    private String instructions = "";
    private String version = "0";
    private @Nullable Provider<? extends Middleware<Request, Response>> limit;
    private @Nullable Sync sync;

    private Builder(ApplicationCode application) {
      this.application = Objects.requireNonNull(application);
    }

    /**
     * Adds tools, in the order {@code tools/list} answers them. Each is checked at start-up and by
     * the {@code mcp-tools} command.
     *
     * @param values the tools
     * @return this builder
     */
    public Builder tools(McpTool... values) {
      tools.addAll(List.of(values));
      return this;
    }

    /**
     * The text an agent is given about the server as a whole: what the application is and how its
     * tools fit together. Written in code; never put stored data in it.
     *
     * @param text the instructions
     * @return this builder
     */
    public Builder instructions(String text) {
      this.instructions = Objects.requireNonNull(text);
      return this;
    }

    /**
     * The version an agent is told the server has (default {@code 0}).
     *
     * @param value the version
     * @return this builder
     */
    public Builder version(String value) {
      this.version = Objects.requireNonNull(value);
      return this;
    }

    /**
     * The endpoint's rate limit, required when {@code mcp.enabled} is true: a route middleware,
     * usually {@code RateLimit.by(limiter, KeyResolvers.principal()).build()}. Every MCP request
     * passes it once.
     *
     * @param middleware the limit
     * @return this builder
     */
    public Builder limit(Middleware<Request, Response> middleware) {
      Objects.requireNonNull(middleware);
      this.limit = lookup -> middleware;
      return this;
    }

    /**
     * The endpoint's rate limit, built from the application's services when the endpoint is
     * enabled: for a limiter that needs one (the Redis limiter, which one budget every replica
     * shares).
     *
     * <pre>{@code
     * .limit(lookup -> RateLimit.by(RedisRateLimiter.create("mcp", lookup.get(RedisConnection.class),
     *     RateLimitPolicy.of(120, Duration.ofMinutes(1))), KeyResolvers.principal()).build())
     * }</pre>
     *
     * @param provider builds the limit
     * @return this builder
     */
    public Builder limit(Provider<? extends Middleware<Request, Response>> provider) {
      this.limit = Objects.requireNonNull(provider);
      return this;
    }

    /**
     * Declares the endpoint to the platform with the other definitions (contract section 4.5):
     * {@code .sync(PlatformResources.sync())} from the flowcatalyst module. While {@code
     * mcp.enabled} is true the definition sync then sends the canonical {@code mcp.public-url} as
     * the application's resource, last; without it no agent can get a token for the endpoint.
     *
     * @param value the flowcatalyst module's sync
     * @return this builder
     */
    public Builder sync(Sync value) {
      this.sync = Objects.requireNonNull(value);
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public McpModule build() {
      return new McpModule(this);
    }
  }
}
