package io.flowcatalyst.framework.mcp.interop;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.PrincipalId;
import io.flowcatalyst.framework.context.PrincipalKind;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.http.ContextResolver;
import io.flowcatalyst.framework.http.ResourceAudience;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.ResourceResolver;
import io.flowcatalyst.framework.http.HttpException;
import io.flowcatalyst.framework.http.NoBody;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.PathParam;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.validate.Rules;
import io.flowcatalyst.framework.validate.Validator;
import io.flowcatalyst.framework.http.vertx.HttpServer;
import io.flowcatalyst.framework.http.vertx.VertxHttpModule;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.mcp.McpModule;
import io.flowcatalyst.framework.mcp.McpTool;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.client.transport.HttpClientStreamableHttpTransport;
import io.modelcontextprotocol.spec.McpSchema;
import java.nio.file.Path;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.Set;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.io.TempDir;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;
import org.junit.jupiter.api.Test;

/**
 * The framework's MCP endpoint against the official MCP Java SDK's client. The SDK is a test
 * dependency of this module only, never of the framework. Its client speaks the revisions up to
 * 2025-11-25 (the one that opens with {@code initialize}); the stateless 2026-07-28 revision is
 * checked against the official Go SDK's client in {@code go/mcp/interop} and by {@code
 * McpEndpointTest}.
 */
class OfficialClientTest {

  record Thing(String id, String name) {}

  record RenameBody(String name) {
    static final Validator<RenameBody> V = Validator.of(RenameBody.class).field("name", RenameBody::name, Rules.notBlank());
  }

  static final PathParam<String> THING_ID = PathParam.string("thingId");
  static final Operation<NoBody, Thing> GET =
      Operation.get("/api/things/{thingId}", Thing.class)
          .id("getThing")
          .summary("Read a thing")
          .path(THING_ID)
          .permission("things:thing:read")
          .build();
  static final Operation<RenameBody, Thing> RENAME =
      Operation.post("/api/things/{thingId}/rename", RenameBody.V, Thing.class)
          .id("renameThing")
          .summary("Rename a thing")
          .path(THING_ID)
          .permission("things:thing:manage")
          .build();

  /** The token {@code agent} stands for one issued for the endpoint's resource. */
  static final ResourceResolver RESOLVER =
      new ResourceResolver() {
        @Override
        public Context resolve(Request request) {
          if (!"Bearer agent".equals(request.header("Authorization"))) {
            throw new HttpException(401, "UNAUTHENTICATED", "authentication is required");
          }
          return Context.of(new ClientId("acme"))
              .withPrincipal(new PrincipalId("agent"), PrincipalKind.SERVICE)
              .withPermissions(Set.of("things:admin:mcp:call", "things:thing:read", "things:thing:manage"));
        }

        @Override
        public Context resolveResource(Request request, ResourceAudience audience) {
          return resolve(request);
        }
      };

  static Module things() {
    return new Module() {
      @Override
      public String id() {
        return "things";
      }

      @Override
      public void register(AppBuilder app) {
        OpenApi.declare(app, GET, RENAME);
        app.provide(ContextResolver.class, lookup -> RESOLVER);
      }

      @Override
      public void boot(App app) {
        Routes rt = app.get(Routes.class).forModule(id());
        rt.bind(
            GET,
            r ->
                r.path(THING_ID).equals("missing")
                    ? Outcome.failed(404, "NOT_FOUND", "there is no such thing")
                    : Outcome.ok(new Thing(r.path(THING_ID), "A thing")));
        rt.bind(RENAME, r -> Outcome.ok(new Thing(r.path(THING_ID), r.body().name())));
      }
    };
  }

  @TempDir static Path dir;
  static App app;
  static String base;

  @BeforeAll
  static void serve() {
    app =
        App.builder()
            .configDirectory(dir)
            .environment(
                Map.of(
                    "APP_ENV", "test",
                    "HTTP_HOST", "127.0.0.1",
                    "HTTP_PORT", "0",
                    "MCP_ENABLED", "true",
                    "MCP_PUBLIC_URL", "https://things.example.com/mcp",
                    "MCP_AUTHORIZATION_SERVER", "https://platform.example.com"))
            .module(things())
            .module(new VertxHttpModule())
            .module(
                McpModule.builder(new ApplicationCode("things"))
                    .instructions("Things, for a test.")
                    .tools(
                        McpTool.of(GET, "get_thing", "Read one thing by its id."),
                        McpTool.of(RENAME, "rename_thing", "Rename a thing.").writes().idempotent())
                    .limit((request, next) -> next.handle(request))
                    .build())
            .start();
    base = "http://127.0.0.1:" + app.get(HttpServer.class).port();
  }

  @AfterAll
  static void stop() {
    app.close();
  }

  static McpSyncClient connect(String token, String version) {
    HttpClientStreamableHttpTransport transport =
        HttpClientStreamableHttpTransport.builder(base)
            .endpoint("/mcp")
            .supportedProtocolVersions(List.of(version))
            .httpRequestCustomizer(
                (request, method, uri, body, context) -> {
                  if (!token.isEmpty()) {
                    request.header("Authorization", "Bearer " + token);
                  }
                })
            .build();
    McpSyncClient client =
        McpClient.sync(transport)
            .clientInfo(new McpSchema.Implementation("interop", "1"))
            .requestTimeout(Duration.ofSeconds(10))
            .initializationTimeout(Duration.ofSeconds(10))
            .build();
    client.initialize();
    return client;
  }

  static String text(McpSchema.CallToolResult res) {
    assertThat(res.content()).isNotEmpty();
    return ((McpSchema.TextContent) res.content().getFirst()).text();
  }

  @ParameterizedTest
  @ValueSource(strings = {"2025-11-25", "2025-06-18", "2025-03-26"})
  void theOfficialClientListsAndCallsTools(String version) {
    try (McpSyncClient client = connect("agent", version)) {
      McpSchema.InitializeResult init = client.getCurrentInitializationResult();
      assertThat(init.protocolVersion()).isEqualTo(version);
      assertThat(init.capabilities().tools()).isNotNull();
      assertThat(init.instructions()).isEqualTo("Things, for a test.");
      assertThat(init.serverInfo().name()).isEqualTo("things");

      List<McpSchema.Tool> tools = client.listTools().tools();
      assertThat(tools).extracting(McpSchema.Tool::name).containsExactly("get_thing", "rename_thing");
      McpSchema.Tool get = tools.get(0);
      McpSchema.Tool rename = tools.get(1);
      assertThat(get.title()).isEqualTo("Read a thing");
      assertThat(get.annotations().readOnlyHint()).isTrue();
      assertThat(get.inputSchema()).containsKey("properties");
      assertThat(get.outputSchema()).containsEntry("type", "object");
      assertThat(rename.annotations().readOnlyHint()).isFalse();
      assertThat(rename.annotations().idempotentHint()).isTrue();
      assertThat(rename.annotations().destructiveHint()).isFalse();

      McpSchema.CallToolResult res = client.callTool(new McpSchema.CallToolRequest("get_thing", Map.of("thingId", "th_1")));
      assertThat(res.isError()).isNotEqualTo(Boolean.TRUE);
      assertThat(text(res)).isEqualTo("{\"id\":\"th_1\",\"name\":\"A thing\"}");
      assertThat(res.structuredContent()).isInstanceOfSatisfying(Map.class, m -> assertThat(m.get("id")).isEqualTo("th_1"));

      res = client.callTool(new McpSchema.CallToolRequest("rename_thing", Map.of("thingId", "th_1", "body", Map.of("name", "Lamp"))));
      assertThat(res.isError()).isNotEqualTo(Boolean.TRUE);
      assertThat(text(res)).isEqualTo("{\"id\":\"th_1\",\"name\":\"Lamp\"}");

      // a refusal of the operation reaches the model as a tool error, not as a protocol error
      res = client.callTool(new McpSchema.CallToolRequest("get_thing", Map.of("thingId", "missing")));
      assertThat(res.isError()).isTrue();
      assertThat(text(res)).contains("\"error\":\"NOT_FOUND\"");
      res = client.callTool(new McpSchema.CallToolRequest("rename_thing", Map.of("thingId", "th_1", "body", Map.of("name", " "))));
      assertThat(res.isError()).isTrue();
      assertThat(text(res)).contains("\"name\":\"NOT_BLANK");
      assertThatThrownBy(() -> client.callTool(new McpSchema.CallToolRequest("no_such_tool", Map.of())))
          .hasMessageContaining("Unknown tool");
    }
  }

  @Test
  void theOfficialClientIsRefusedWithoutAToken() {
    assertThatThrownBy(() -> connect("", "2025-11-25").close()).isInstanceOf(RuntimeException.class);
    assertThatThrownBy(() -> connect("stolen", "2025-11-25").close()).isInstanceOf(RuntimeException.class);
  }
}
