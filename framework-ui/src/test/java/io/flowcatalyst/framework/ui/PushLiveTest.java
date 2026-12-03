package io.flowcatalyst.framework.ui;

import static org.assertj.core.api.Assertions.assertThat;

import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.TestClient;
import io.flowcatalyst.framework.http.TestResponse;
import io.flowcatalyst.framework.ui.kit.Markup;
import java.time.Duration;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;

/** Tests {@link PushLive} Datastar SSE streaming and fallback behaviour. */
class PushLiveTest {

  @Test
  void rendersInitialDatastarPatchWhenPushHubAbsentAndFallbackDisabled() {
    UiAssets assets = UiAssets.load();
    Views views = Views.builder(assets).build();
    AtomicInteger renders = new AtomicInteger();

    Routes routes = new Routes();
    routes.get(
        "/live",
        req ->
            PushLive.stream(
                req,
                views,
                null,
                Context.of(new ClientId("acme")),
                List.of("orders:board:main"),
                patches -> {
                  int n = renders.incrementAndGet();
                  patches.outer(Markup.raw("<div id=\"board\">v" + n + "</div>"));
                },
                PushLive.Options.defaults().withFallbackPoll(Duration.ZERO)));

    TestClient client = TestClient.of(routes);
    TestResponse resp = client.get("/live").header("Datastar-Request", "true").send();
    assertThat(resp.status()).isEqualTo(200);
    assertThat(resp.body()).contains("event: datastar-patch-elements");
    assertThat(resp.body()).contains("<div id=\"board\">v1</div>");
    assertThat(renders.get()).isEqualTo(1);
  }
}
