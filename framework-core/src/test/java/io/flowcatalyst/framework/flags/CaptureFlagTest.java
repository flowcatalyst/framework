package io.flowcatalyst.framework.flags;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.ContextPlacement;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.flags.FlagDefinition.Governance;
import io.flowcatalyst.framework.flags.FlagDefinition.Lifecycle;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.metrics.MetricsSnapshot;
import io.flowcatalyst.framework.trace.CollectingExporter;
import io.flowcatalyst.framework.trace.Kind;
import io.flowcatalyst.framework.trace.Origin;
import io.flowcatalyst.framework.trace.Span;
import io.flowcatalyst.framework.trace.Tracer;
import java.nio.file.Path;
import java.time.InstantSource;
import java.util.Map;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/**
 * The {@code tracing-capture} flag keeps every trace of the client it is on for (tracing contract,
 * section 7): the port of {@code go/flags/capture_test.go}.
 */
final class CaptureFlagTest {

  private static final BoolFlag FLAG_LOCATING = BoolFlag.of("locating.enabled", false);

  @TempDir Path dir;

  private static double gauge(App app, String name) {
    for (MetricsSnapshot.Family f : app.get(Metrics.class).snapshot().families()) {
      if (f.name().equals(name) && f.samples().size() == 1) {
        return f.samples().get(0).value();
      }
    }
    return -1;
  }

  /** One piece of work for a client: a root span the framework places the client's Context beside. */
  private static void work(App app, String client) {
    Span root = app.get(Tracer.class).root(Kind.SERVER, "GET /orders " + client, Origin.none());
    root.run(() -> ContextPlacement.place(Context.of(new ClientId(client))));
    root.end();
  }

  @Test
  void theCaptureFlagKeepsEveryTraceOfTheClientItIsOnFor() {
    CollectingExporter exporter = new CollectingExporter();
    FakeFlags fake = new FakeFlags(InstantSource.system());
    App app =
        App.builder()
            .name("capture-demo")
            .configDirectory(dir)
            .environment(Map.of("APP_ENV", "test", "TRACING_SAMPLE_RATIO", "0"))
            .traceExporter(exporter)
            .module(FlagsModule.builder().flag(FLAG_LOCATING).driver(FlagsModule.memory(fake)).build())
            .start();
    Flags flags = app.get(Flags.class);
    assertThat(flags.definitions()).as("the module adds its own flag after the application's")
        .extracting(FlagDefinition::key)
        .containsExactly("locating.enabled", "tracing-capture");

    work(app, "acme"); // off: nothing is kept at a share of zero
    assertThat(gauge(app, "fw_tracing_capture_clients")).isZero();
    assertThat(gauge(app, "fw_tracing_capture_all")).isZero();

    fake.setBoolForClient(Flags.TRACING_CAPTURE, new ClientId("acme"), true);
    flags.refresh();
    work(app, "acme");
    work(app, "globex");
    assertThat(gauge(app, "fw_tracing_capture_clients")).isEqualTo(1);
    assertThat(gauge(app, "fw_tracing_capture_all")).isZero();

    fake.setBool(Flags.TRACING_CAPTURE, true); // for every client
    flags.refresh();
    work(app, "initech");
    assertThat(gauge(app, "fw_tracing_capture_all")).isEqualTo(1);

    fake.kill(Flags.TRACING_CAPTURE.key(), true); // killed: off for all, whatever is stored
    flags.refresh();
    work(app, "umbrella");
    assertThat(gauge(app, "fw_tracing_capture_clients")).isZero();
    assertThat(gauge(app, "fw_tracing_capture_all")).isZero();

    app.close();
    assertThat(exporter.names())
        .as("acme once the switch was on, and initech once it was on for all")
        .containsExactly("GET /orders acme", "GET /orders initech");
  }

  @Test
  void theCaptureFlagIsTheFrameworksOwn() {
    FlagDefinition def = Flags.TRACING_CAPTURE.definition();
    assertThat(def.defaultBool()).as("off by default").isFalse();
    assertThat(def.governance()).isEqualTo(Governance.OPERATORS_ONLY);
    assertThat(def.lifecycle()).isEqualTo(Lifecycle.PERMANENT);
    assertThat(def.exposeToClient()).as("never exposed to a client").isFalse();
    assertThat(def.reviewAfter()).as("no expiry").isNull();
    assertThatThrownBy(() -> FlagsModule.builder().flag(BoolFlag.of("tracing-capture", true)))
        .as("an application declared tracing-capture itself")
        .isInstanceOf(IllegalArgumentException.class)
        .hasMessageContaining("tracing-capture")
        .hasMessageContaining("the framework's own flag");
  }
}
