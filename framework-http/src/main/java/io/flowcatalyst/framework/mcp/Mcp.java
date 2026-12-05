package io.flowcatalyst.framework.mcp;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.pipeline.Middleware;
import java.util.ArrayList;
import java.util.List;
import java.util.Objects;
import org.jspecify.annotations.Nullable;

/** Linear Declare &rarr; Build entry point for the Model Context Protocol (MCP) endpoint. */
public final class Mcp {

  public static final String ID = McpModule.ID;

  private Mcp() {}

  /** Declares MCP settings, tools, and the {@code mcp-tools} declaration-phase command. */
  public static Declared declare(FwApp app, ApplicationCode application, McpTool... tools) {
    return declare(app, application, List.of(tools));
  }

  /** Declares MCP settings, tools, and the {@code mcp-tools} declaration-phase command. */
  public static Declared declare(FwApp app, ApplicationCode application, List<McpTool> tools) {
    List<McpTool> copy = List.copyOf(tools);
    Declarer d = app.module(ID);
    d.claimComponent("mcp");
    d.declare(McpModule.ENABLED);
    d.declare(McpModule.PATH);
    d.declare(McpModule.PUBLIC_URL);
    d.declare(McpModule.AUTHORIZATION_SERVER);
    d.declare(McpModule.ACCEPT_ISSUER_AUDIENCE);
    d.declare(McpModule.ALLOWED_ORIGINS);
    d.declare(McpModule.MAX_RESULT_BYTES);
    d.contribute(McpModule.Declared.class, new McpModule.Declared(copy));
    d.declarationCommand(new McpModule.ToolsCommand());
    return new Declared(application, copy);
  }

  /** Starts a linear builder to validate and mount the MCP endpoint. */
  public static Builder builder(Boot boot, Declared declared) {
    return new Builder(boot, declared);
  }

  /** Declared MCP configuration returned by {@link #declare}. */
  public static final class Declared {
    private final ApplicationCode application;
    private final List<McpTool> tools;

    private Declared(ApplicationCode application, List<McpTool> tools) {
      this.application = application;
      this.tools = tools;
    }

    public ApplicationCode application() {
      return application;
    }

    public List<McpTool> tools() {
      return tools;
    }
  }

  /** Linear builder for mounting the MCP endpoint. */
  public static final class Builder {
    private final Boot boot;
    private final Declared declared;
    private String instructions = "";
    private String version = "0";
    private @Nullable Middleware<Request, Response> limit;

    private Builder(Boot boot, Declared declared) {
      this.boot = boot;
      this.declared = declared;
    }

    public Builder instructions(String instructions) {
      this.instructions = Objects.requireNonNull(instructions, "instructions");
      return this;
    }

    public Builder version(String version) {
      this.version = Objects.requireNonNull(version, "version");
      return this;
    }

    public Builder limit(Middleware<Request, Response> limit) {
      this.limit = Objects.requireNonNull(limit, "limit");
      return this;
    }

    /** Validates tools and settings and, when {@code mcp.enabled} is true, mounts the endpoint. */
    public void mount(Routes routes) {
      List<Problem> problems = new ArrayList<>();
      ToolSpecs.Compiled compiled =
          McpModule.compiled(
              declared.tools(), OpenApi.operations(boot), OpenApi.operationsDocument(boot));
      for (String p : compiled.problems()) {
        problems.add(Problem.of(ID, "tools", p));
      }
      Config config = boot.config();
      if (!config.get(McpModule.ENABLED)) {
        if (!problems.isEmpty()) {
          throw new StartupException(problems);
        }
        return;
      }
      Middleware<Request, Response> middleware = limit;
      if (middleware == null) {
        problems.add(
            Problem.of(ID, "limit", "the MCP endpoint needs a rate limit (Mcp.Builder.limit)"));
      }
      String path = config.get(McpModule.PATH);
      boolean local = config.environment().equals("local") || config.environment().equals("test");
      String resource = "";
      switch (McpModule.resource(config)) {
        case ResourceUris.Accepted a -> resource = a.uri();
        case ResourceUris.Refused r ->
            problems.add(Problem.of(ID, McpModule.PUBLIC_URL.key(), r.reason()));
      }
      String issuer = McpModule.settingOr(config, McpModule.AUTHORIZATION_SERVER, "auth.issuer", "");
      String issuerProblem = McpModule.checkUrl(issuer, local);
      if (issuerProblem != null) {
        problems.add(Problem.of(ID, McpModule.AUTHORIZATION_SERVER.key(), issuerProblem));
      }
      if (!problems.isEmpty() || middleware == null) {
        throw new StartupException(problems);
      }
      McpEndpoint.Settings settings =
          new McpEndpoint.Settings(
              declared.application(),
              path,
              resource,
              config.get(McpModule.ACCEPT_ISSUER_AUDIENCE)
                  ? McpModule.ACCEPT_ISSUER_AUDIENCE.key()
                  : "",
              issuer,
              config.get(McpModule.ALLOWED_ORIGINS),
              config.get(McpModule.MAX_RESULT_BYTES),
              instructions,
              version);
      McpEndpoint endpoint =
          new McpEndpoint(
              settings, compiled.specs(), middleware, boot.metrics(), boot.monotonicClock());
      endpoint.mount(routes.forModule(ID));
    }
  }
}
