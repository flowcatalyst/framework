package io.flowcatalyst.framework.mcp;

import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Declarations;
import io.flowcatalyst.framework.core.FwApp;
import java.io.IOException;
import java.io.UncheckedIOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;

/**
 * Keeps the committed tool list current (MCP contract section 7): a unit test lists the tools from
 * the application's modules, with no configuration and no database, as the {@code mcp-tools}
 * command does, and fails when the committed file differs. A new tool, or a changed field an agent
 * sends, then shows up in review as a change to that file.
 *
 * <pre>{@code
 * @Test
 * void theCommittedToolListIsCurrent() {
 *   McpTesting.assertCommitted(MyApp.builder(), Path.of("web/mcp-tools.json"));
 * }
 * }</pre>
 *
 * <p>Run the test with {@code -Dmcp.update=true} to write the file instead, then review the diff
 * and commit it.
 */
public final class McpTesting {

  private McpTesting() {}

  /**
   * The tool list the builder's modules declare, as {@code mcp-tools} prints it.
   *
   * @param app the application's builder, not started; it is used up
   * @return the document
   * @throws AssertionError with every problem: a tool that breaks a rule, no {@link McpModule}
   */
  public static String toolsDocument(AppBuilder app) {
    return toolsDocument(app.declarations());
  }

  /** The tool list declared on {@code app}, as {@code mcp-tools} prints it. */
  public static String toolsDocument(FwApp app) {
    return toolsDocument(app.declarations());
  }

  /** The tool list in {@code declarations}, as {@code mcp-tools} prints it. */
  public static String toolsDocument(Declarations declarations) {
    ToolSpecs.Compiled compiled = McpModule.compiled(declarations);
    if (!compiled.problems().isEmpty()) {
      throw new AssertionError("the tools cannot be listed:\n  - " + String.join("\n  - ", compiled.problems()));
    }
    return ToolSpecs.document(compiled.specs());
  }

  /**
   * Fails unless the committed tool list equals the one the builder's modules declare.
   *
   * @param app the application's builder, not started; it is used up
   * @param committed the committed file, for example {@code web/mcp-tools.json}
   * @throws AssertionError with every problem, or naming the first line that differs
   */
  public static void assertCommitted(AppBuilder app, Path committed) {
    assertCommitted(app.declarations(), committed);
  }

  /** Fails unless the committed tool list equals the one declared on {@code app}. */
  public static void assertCommitted(FwApp app, Path committed) {
    assertCommitted(app.declarations(), committed);
  }

  /** Fails unless the committed tool list equals the one in {@code declarations}. */
  public static void assertCommitted(Declarations declarations, Path committed) {
    String json = toolsDocument(declarations);
    try {
      if (Boolean.getBoolean("mcp.update")) {
        Path parent = committed.toAbsolutePath().getParent();
        if (parent != null) {
          Files.createDirectories(parent);
        }
        Files.writeString(committed, json, StandardCharsets.UTF_8);
        return;
      }
      if (!Files.exists(committed)) {
        throw new AssertionError(
            committed + " does not exist; write it with the mcp-tools command (java -jar app.jar mcp-tools --out "
                + committed + ") or run this test with -Dmcp.update=true, then commit it");
      }
      String current = Files.readString(committed, StandardCharsets.UTF_8);
      if (!current.equals(json)) {
        throw new AssertionError(
            committed + " is stale: the tools or their operations changed and the list was not regenerated (run with"
                + " -Dmcp.update=true or the mcp-tools command, then commit)\n" + firstDifference(current, json));
      }
    } catch (IOException e) {
      throw new UncheckedIOException(e);
    }
  }

  private static String firstDifference(String committed, String generated) {
    String[] a = committed.split("\n", -1);
    String[] b = generated.split("\n", -1);
    for (int i = 0; i < Math.max(a.length, b.length); i++) {
      String x = i < a.length ? a[i] : "(end of file)";
      String y = i < b.length ? b[i] : "(end of file)";
      if (!x.equals(y)) {
        return "line " + (i + 1) + ":\n- " + x + "\n+ " + y;
      }
    }
    return "";
  }
}
