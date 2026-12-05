package io.flowcatalyst.framework.flowcatalyst;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.longrun.Delivery;
import io.flowcatalyst.framework.longrun.Disposition;
import io.flowcatalyst.framework.longrun.LongRuns;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import tools.jackson.databind.JsonNode;

/**
 * The receiving half of long-running operations (long-running operations contract, section 6.1;
 * the Go build's {@code flowcatalyst.ServeLongRuns}). It tells the long-run module where the platform
 * delivers the runs' dispatch jobs, {@code
 * {flowcatalyst.subscription-target-base-url}{flowcatalyst.receivers.path}/dispatch/long-runs}, with
 * the application's code on the platform as the first segment of every job's code, and registers the
 * one handler of the named dispatch endpoint {@code long-runs} for the pattern {@code
 * {application}:long-run:*}. The handler gives each delivery to {@link LongRuns#deliver} with the
 * delivery's context (the application's service principal, acting for the run's client) and answers
 * what it decides: ack, or defer when another delivery holds the run. An exception is a 503 and the
 * platform delivers the job again.
 *
 * <p>It also adds the event type {@code {application}:long-run:run:ended} to the definitions the
 * sync sends, unless the application declared it itself: the long-run module writes that event when
 * a run ends, and an application subscribes to it like any other event type of its own.
 *
 * <p>List it after {@code LongRunModule}. With {@code flowcatalyst.enabled} true it needs {@code
 * flowcatalyst.subscription-target-base-url} and the receivers (start-up is refused otherwise), and it
 * refuses a long-run module built with {@code localDelivery()}: a run has one deliverer. With the
 * module disabled nothing delivers a dispatch job, so it registers nothing, logs a warning, and a run
 * cannot be started, unless the long-run module delivers the jobs itself ({@code localDelivery()},
 * {@code APP_ENV} local or test).
 */
public final class LongRunReceiverModule implements Module {

  /** The module's id. */
  public static final String ID = "longrun-receiver";

  /** The display name of the event type of a run that ended. */
  static final String ENDED_NAME = "Long run ended";

  /** The description of the event type of a run that ended. */
  static final String ENDED_DESCRIPTION =
      "A long-running operation reached a terminal state: SUCCEEDED, FAILED or CANCELLED. The data names the run, its kind, its"
          + " state, the error code of a failed run, who started it and the instants; never its parameters, checkpoint, result or"
          + " error message.";

  private static final Logger LOG = LoggerFactory.getLogger(LongRunReceiverModule.class);

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.contribute(ApplicationEventType.class, new ApplicationEventType(ID, ":long-run:run:ended", ENDED_NAME, ENDED_DESCRIPTION));
  }

  /** Declares the {@code {app}:long-run:run:ended} platform event type for linear assembly. */
  public static void declare(FwApp app) {
    app.module(ID)
        .contribute(
            ApplicationEventType.class,
            new ApplicationEventType(ID, ":long-run:run:ended", ENDED_NAME, ENDED_DESCRIPTION));
  }

  /** Connects {@code runs} to the platform's dispatch receiver during linear boot. */
  public static void mount(Boot boot, PlatformClient client, Receivers receivers, LongRuns runs) {
    mount(boot.config(), client, receivers, runs);
  }

  @Override
  public void boot(App app) {
    mount(app.config(), app.get(PlatformClient.class), app.get(Receivers.class), app.get(LongRuns.class));
  }

  private static void mount(Config config, PlatformClient client, Receivers receivers, LongRuns runs) {
    if (!client.isEnabled()) {
      if (runs.deliversLocally()) {
        LOG.info(
            "flowcatalyst: the module is disabled; the dispatch jobs of long-running operations are delivered in this process"
                + " (LongRuns.builder(...).localDelivery())");
      } else {
        LOG.warn(
            "flowcatalyst: the module is disabled, so nothing delivers the dispatch jobs of long-running operations; a run cannot"
                + " be started");
      }
      return;
    }
    if (runs.deliversLocally()) {
      throw new StartupException(
          List.of(
              Problem.of(
                  FlowCatalystModule.ID,
                  "LongRunReceiver",
                  "the long-run module was built with localDelivery(), which delivers the runs' dispatch jobs in this process; it cannot"
                      + " be used together with the platform's receiver: remove the option, or set flowcatalyst.enabled to false")));
    }
    List<Problem> problems = new ArrayList<>();
    if (config.find(FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL).isEmpty()) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL.key(),
              "required to run long-running operations: the platform delivers their dispatch jobs to this service's own receiver"));
    }
    if (!config.get(FlowCatalystModule.RECEIVERS_ENABLED)) {
      problems.add(
          Problem.of(
              FlowCatalystModule.ID,
              FlowCatalystModule.RECEIVERS_ENABLED.key(),
              "must be true to run long-running operations: their dispatch jobs are delivered to the receivers"));
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    String application = client.application().value();
    try {
      runs.deliverTo(application, receivers.dispatchTarget(LongRuns.ENDPOINT_NAME));
    } catch (IllegalStateException | IllegalArgumentException e) {
      throw new StartupException(
          List.of(
              Problem.of(
                  FlowCatalystModule.ID,
                  FlowCatalystModule.SUBSCRIPTION_TARGET_BASE_URL.key(),
                  String.valueOf(e.getMessage()))));
    }
    receivers.onDispatch(
        LongRuns.ENDPOINT_NAME,
        LongRuns.jobCodePattern(application),
        (cx, delivery) -> {
          Optional<JsonNode> data = delivery.data();
          Delivery d =
              data.isPresent()
                  ? Delivery.fromJson(data.get())
                  : Delivery.fromJson(new String(delivery.rawBody(), StandardCharsets.UTF_8));
          Disposition out = runs.deliver(cx, d);
          return out instanceof Disposition.Retry retry ? DispatchResult.defer(retry.in()) : DispatchResult.ack();
        });
  }
}
