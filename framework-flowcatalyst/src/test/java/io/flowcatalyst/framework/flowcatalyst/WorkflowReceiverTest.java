package io.flowcatalyst.framework.flowcatalyst;

import static org.assertj.core.api.Assertions.assertThat;

import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.PrincipalId;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppOptions;
import io.flowcatalyst.framework.core.Running;
import io.flowcatalyst.framework.database.Database;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.database.PostgresFixture;
import io.flowcatalyst.framework.partitions.Partitions;
import io.flowcatalyst.framework.partitions.Retention;
import io.flowcatalyst.framework.workflow.RunState;
import io.flowcatalyst.framework.workflow.StateOptions;
import io.flowcatalyst.framework.workflow.Transition;
import io.flowcatalyst.framework.workflow.WorkflowKind;
import io.flowcatalyst.framework.workflow.WorkflowOptions;
import io.flowcatalyst.framework.workflow.WorkflowSink;
import io.flowcatalyst.framework.workflow.WorkflowSpec;
import io.flowcatalyst.framework.workflow.Workflows;
import java.net.URI;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.time.InstantSource;
import java.util.List;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class WorkflowReceiverTest {

  @Test
  void processDefinitionsContainDeterministicMermaidDiagrams(@TempDir Path dir) throws Exception {
    PostgresFixture pg = PostgresFixture.start();
    pg.createDatabase("wf_recv_1");
    InstantSource clock = InstantSource.fixed(Instant.parse("2026-12-11T10:00:00Z"));
    Files.writeString(
        dir.resolve("application.yaml"),
        """
        database:
          default: main
          instances:
            main: { url: %s, username: %s, password: %s }
        """
            .formatted(pg.jdbcUrl("wf_recv_1"), pg.username(), pg.password()));

    App app =
        App.create(
            "orders",
            AppOptions.builder()
                .configDirectory(dir)
                .instantSource(clock)
                .environment(java.util.Map.of("APP_ENV", "test", "WORKFLOW_REPAIR_INTERVAL", "0s"))
                .shutdownHook(false)
                .build());
    Databases.declare(app);
    Partitions.declare(app);
    Workflows.Declared wfDecl = Workflows.declare(app);
    WorkflowReceiver.declare(app);

    WorkflowKind<String, String, String> kind =
        WorkflowKind.builder("quote-approval", String.class, String.class, String.class)
            .initialState("review")
            .description("Customer quote sign-off")
            .build();
    WorkflowSpec<String, String, String> spec =
        WorkflowSpec.define(kind, s -> s)
            .txState(
                "review",
                ctx -> Transition.complete("approved:" + ctx.data(), ctx.data()),
                StateOptions.builder().label("Review quote").terminal().build());

    try (Running<Workflows> running =
        app.start(
            boot -> {
              Databases dbs = Databases.build(boot);
              Database db = dbs.defaultInstance();
              Partitions.Builder pb = Partitions.builder(boot, dbs);
              for (var tbl : Workflows.tables(Retention.dropAfter(Duration.ofDays(90)))) {
                pb.table(tbl);
              }
              Partitions parts = pb.build();
              Workflows wf = Workflows.builder(boot, wfDecl, db, parts).build();
              wf.register(spec);
              wf.deliverTo("orders", URI.create("https://orders.example.com/fc/dispatch/workflows"));
              return wf;
            })) {
      List<Definition.Process> procs =
          WorkflowReceiver.processDefinitions("orders", running.services());
      assertThat(procs).hasSize(1);
      Definition.Process p = procs.getFirst();
      assertThat(p.code()).isEqualTo("orders:workflow:quote-approval");
      assertThat(p.diagramType()).isEqualTo("mermaid");
      assertThat(p.body())
          .contains("stateDiagram-v2")
          .contains("[*] --> review")
          .contains("state \"Review quote\" as review")
          .contains("review --> [*]");
      assertThat(running.services().view(Context.ofService(new ClientId("acme"), new PrincipalId("svc")), "wfr_missing"))
          .isEmpty();
      assertThat(RunState.COMPLETED.isTerminal()).isTrue();
      assertThat(WorkflowOptions.StartOptions.create()).isNotNull();
      assertThat(WorkflowSink.direct((c, j) -> {}, (c, e) -> {})).isNotNull();
    }
  }
}
