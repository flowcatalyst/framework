package io.flowcatalyst.framework.examples.ordersjte;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.http.ContextResolver;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.TestClient;
import io.flowcatalyst.framework.http.TestResponse;
import java.util.Map;
import org.junit.jupiter.api.Test;

/**
 * The admin pages are mounted in the demo: the index goes to the first section, about and
 * configuration render in the admin shell, and the demo's own section is listed beside them.
 */
class OrdersAdminTest {

  @Test
  void theAdminPagesAreMounted() {
    try (App app = OrdersJteDemo.builder().environment(Map.of("APP_ENV", "test", "HTTP_PORT", "0")).start()) {
      TestClient client = TestClient.of(app.get(Routes.class), app.get(ContextResolver.class));
      TestResponse index = client.get("/admin").send();
      assertThat(index.status()).isEqualTo(303);
      assertThat(index.header("Location")).isEqualTo("/admin/about");
      Map<String, String> pages = Map.of("/admin/about", "id=\"admin-about\"", "/admin/config", "app.health.timeout", "/admin/orders", "id=\"orders-admin-counts\"");
      pages.forEach(
          (target, want) -> {
            TestResponse r = client.get(target).send();
            assertThat(r.status()).as(target).isEqualTo(200);
            assertThat(r.body()).as(target).contains(want, "href=\"/admin/orders\"", "href=\"/orders\"", "Back to the application");
          });
      assertThat(client.get("/orders").send().body()).contains("href=\"/admin\"");
    }
  }

  @Test
  void theDemoAdministratorIsRefusedOutsideLocalAndTest() {
    assertThatThrownBy(() -> OrdersJteDemo.builder().environment(Map.of("APP_ENV", "production", "HTTP_PORT", "0")).start().close())
        .hasStackTraceContaining("runs only with APP_ENV local or test");
  }
}
