package io.flowcatalyst.framework.http.vertx;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.Launch;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.http.HttpServer;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.datastar.Datastar;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import java.io.ByteArrayOutputStream;
import java.io.PrintStream;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import org.junit.jupiter.api.Test;

class VertxHttpModuleTest {

  @Test
  void servesJsonStreamingAndDrainHooksOverVertxWithVirtualThreads() throws Exception {
    AtomicBoolean beforeDrainRan = new AtomicBoolean();
    Module appMod =
        Module.onBoot(
            "demo",
            app -> {
              Routes routes = app.get(Routes.class).forModule("demo");
              routes.get("/hello", r -> Response.json(200, Map.of("ok", true)));
              routes.post(
                  "/echo",
                  r -> Response.text(200, new String(r.bodyBytes(), StandardCharsets.UTF_8)));
              routes.get(
                  "/sse",
                  r ->
                      Datastar.stream(
                          r,
                          sse -> {
                            sse.ping();
                            sse.patchElements("<div id=\"a\">hi</div>");
                          }));
              app.get(HttpServer.class).beforeDrain(() -> beforeDrainRan.set(true));
            });

    try (App app =
        App.builder()
            .environment(Map.of("APP_ENV", "test", "HTTP_PORT", "0"))
            .module(new VertxHttpModule())
            .module(appMod)
            .start()) {
      int port = app.get(HttpServer.class).port();
      HttpClient client = HttpClient.newHttpClient();

      HttpResponse<String> get =
          client.send(
              HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/hello")).GET().build(),
              HttpResponse.BodyHandlers.ofString());
      assertThat(get.statusCode()).isEqualTo(200);
      assertThat(get.body()).contains("\"ok\":true");

      HttpResponse<String> post =
          client.send(
              HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/echo"))
                  .POST(HttpRequest.BodyPublishers.ofString("hello-vertx"))
                  .build(),
              HttpResponse.BodyHandlers.ofString());
      assertThat(post.statusCode()).isEqualTo(200);
      assertThat(post.body()).isEqualTo("hello-vertx");

      HttpResponse<String> sse =
          client.send(
              HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/sse")).GET().build(),
              HttpResponse.BodyHandlers.ofString());
      assertThat(sse.statusCode()).isEqualTo(200);
      assertThat(sse.body()).contains(": ping\n\n");
      assertThat(sse.body()).contains("datastar-patch-elements");

      HttpResponse<String> health =
          client.send(
              HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/health/live"))
                  .GET()
                  .build(),
              HttpResponse.BodyHandlers.ofString());
      assertThat(health.statusCode()).isEqualTo(200);
      assertThat(health.headers().firstValue("traceparent")).isEmpty();
    }
    assertThat(beforeDrainRan).isTrue();
  }

  @Test
  void routesDeclarationCommandListsDeclaredOperations() throws Exception {
    Operation<io.flowcatalyst.framework.http.NoBody, String> listOp =
        Operation.get("/api/widgets", String.class)
            .id("listWidgets")
            .tag("widgets")
            .permission("demo:core:widget:read")
            .build();
    Module api = Module.of("widgets", app -> OpenApi.declare(app, listOp));
    ByteArrayOutputStream buf = new ByteArrayOutputStream();
    Launch res =
        App.builder()
            .module(new VertxHttpModule())
            .module(api)
            .output(new PrintStream(buf, true, StandardCharsets.UTF_8))
            .launch("routes");
    assertThat(res).isEqualTo(new Launch.Ran(0));
    assertThat(buf.toString(StandardCharsets.UTF_8))
        .contains("/api/widgets")
        .contains("listWidgets")
        .contains("demo:core:widget:read");
  }

  @Test
  void maxConnectionsBelowPushMaxStreamsFailsStartup() {
    Module pushStub =
        Module.of(
            "push-stub",
            app -> app.declare(Setting.integer("push.max-streams").withDefault(100)));
    assertThatThrownBy(
            () ->
                App.builder()
                    .environment(
                        Map.of(
                            "APP_ENV", "test",
                            "HTTP_PORT", "0",
                            "HTTP_MAX_CONNECTIONS", "10",
                            "PUSH_MAX_STREAMS", "50"))
                    .module(new VertxHttpModule())
                    .module(pushStub)
                    .start())
        .isInstanceOf(StartupException.class)
        .hasMessageContaining("http.max-connections");
  }
}
