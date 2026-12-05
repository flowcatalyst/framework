package io.flowcatalyst.framework.flowcatalyst;

import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.json.JsonMapper;

/**
 * Receives the platform's mail outcome events (mail contract section 9) on a named dispatch endpoint
 * of the application's own, never chained inside another handler:
 *
 * <pre>{@code
 * App.builder()
 *     .module(new FlowCatalystModule())
 *     .module(MailOutcomes.module(MailOutcomes.ENDPOINT, (cx, delivery, outcome) -> switch (outcome) {
 *       case MailOutcome.Bounced b when b.permanent() -> markUndeliverable(cx, delivery, b);
 *       default -> DispatchResult.ack();
 *     }))
 * }</pre>
 *
 * <p>The module registers the handler on {@code POST {flowcatalyst.receivers.path}/dispatch/{endpoint}}
 * for {@link MailOutcome#PATTERN} and declares the subscription that delivers the outcomes: code
 * {@code mail-outcomes} for the endpoint of that name and {@code mail-outcomes-{endpoint}} otherwise (a
 * dot becomes a dash), to the event types of {@link MailOutcome#EVENT_TYPES}, targeted at the
 * endpoint's path. The platform delivers an application the outcomes of its own mails only, each for
 * the mail's client, so the handler runs in that client's context. A delivery is handled at least
 * once: do the work inside {@code delivery.once(...)}, as every receiver does.
 *
 * <p>The data is decoded into the outcome's type before the handler runs; data that does not decode
 * is rejected. An outcome event type this version does not know is acknowledged and logged at WARN,
 * without its data, so a new platform event does not fill the dead-letter queue.
 *
 * <p>With {@code flowcatalyst.enabled} true it needs {@code flowcatalyst.subscription-target-base-url};
 * with the module disabled it registers the handler and declares nothing. It needs no {@code
 * framework-mail}: an application can receive outcomes in a service other than the one that sends.
 */
public final class MailOutcomes implements Module {

  /** The named dispatch endpoint an application usually receives its mail outcomes on. */
  public static final String ENDPOINT = "mail-outcomes";

  private static final Logger LOG = LoggerFactory.getLogger(MailOutcomes.class);

  private static final JsonMapper JSON = JsonMapper.builder().build();

  /** Handles one mail outcome; answers like a dispatch handler. */
  @FunctionalInterface
  public interface Handler {

    /**
     * Handles one outcome.
     *
     * @param context the delivery's context (the mail's client)
     * @param delivery the delivery, for {@code once} and its metadata
     * @param outcome the decoded outcome
     * @return ack, defer or reject
     * @throws Exception a failure that may pass: answered 503, and the platform delivers again
     */
    DispatchResult handle(Context context, DispatchDelivery delivery, MailOutcome outcome) throws Exception;
  }

  /** The endpoint a module receives on; contributed so the catalog declares its subscription. */
  record Endpoint(String name) {}

  private final String endpoint;
  private final Handler handler;

  private MailOutcomes(String endpoint, Handler handler) {
    this.endpoint = endpoint;
    this.handler = handler;
  }

  /**
   * The module that receives mail outcomes on the named dispatch endpoint {@code endpoint}. List it
   * after {@code FlowCatalystModule}; give each endpoint once.
   *
   * @param endpoint the endpoint's name, usually {@link #ENDPOINT}
   * @param handler the handler
   * @return the module
   */
  /** Declares a mail-outcomes subscription endpoint during linear declaration. */
  public static void declare(Declarer declarer, String endpoint) {
    declarer.contribute(Endpoint.class, new Endpoint(endpoint));
  }

  /** Registers a mail-outcomes dispatch handler on {@code receivers} during linear boot. */
  public static void mount(Receivers receivers, String endpoint, Handler handler) {
    MailOutcomes mo = new MailOutcomes(endpoint, handler);
    receivers.onDispatch(endpoint, MailOutcome.PATTERN, mo::deliver);
  }

  public static MailOutcomes module(String endpoint, Handler handler) {
    return new MailOutcomes(endpoint, handler);
  }

  /**
   * The code of the subscription that delivers the outcomes to {@code endpoint}.
   *
   * @param endpoint the endpoint's name
   * @return {@code mail-outcomes}, or {@code mail-outcomes-{endpoint}} with a dot as a dash
   */
  public static String subscriptionCode(String endpoint) {
    return endpoint.equals(ENDPOINT) ? ENDPOINT : ENDPOINT + "-" + endpoint.replace('.', '-');
  }

  /** The subscription's code, with an underscore as a dash too: one module per endpoint. */
  @Override
  public String id() {
    return subscriptionCode(endpoint).replace('_', '-');
  }

  @Override
  public void register(AppBuilder app) {
    app.contribute(Endpoint.class, new Endpoint(endpoint));
  }

  @Override
  public void boot(App app) {
    // the catalog refuses the subscription's path target without
    // flowcatalyst.subscription-target-base-url when the platform module is enabled
    app.get(Receivers.class).onDispatch(endpoint, MailOutcome.PATTERN, this::deliver);
  }

  private DispatchResult deliver(Context context, DispatchDelivery delivery) throws Exception {
    Optional<JsonNode> given = delivery.data();
    JsonNode data;
    if (given.isPresent()) {
      data = given.get();
    } else {
      byte[] raw = delivery.rawBody();
      data = raw.length == 0 ? JSON.createObjectNode() : JSON.readTree(new String(raw, StandardCharsets.UTF_8));
    }
    Optional<MailOutcome> outcome;
    try {
      outcome = MailOutcome.decode(delivery.eventType(), data);
    } catch (IllegalArgumentException e) {
      return DispatchResult.reject("the data of " + delivery.eventType() + " does not decode into its mail outcome");
    }
    if (outcome.isEmpty()) {
      LOG.atWarn()
          .addKeyValue("event_type", delivery.eventType())
          .addKeyValue("job_id", delivery.jobId())
          .log("flowcatalyst: a mail outcome of a type this version does not know was acknowledged");
      return DispatchResult.ack();
    }
    return handler.handle(context, delivery, outcome.get());
  }

  /** The subscriptions of the contributed endpoints, targeted at {@code {receiversPath}/dispatch/{endpoint}}. */
  static List<Definitions.Contribution> subscriptions(Lookup lookup, String receiversPath) {
    return subscriptionsFrom(lookup.contributions(Endpoint.class), receiversPath);
  }

  static List<Definitions.Contribution> subscriptions(Boot boot, String receiversPath) {
    return subscriptionsFrom(boot.contributions(Endpoint.class), receiversPath);
  }

  private static List<Definitions.Contribution> subscriptionsFrom(
      List<Endpoint> endpoints, String receiversPath) {
    List<Definitions.Contribution> out = new ArrayList<>();
    for (Endpoint e : endpoints) {
      out.add(
          new Definitions.Contribution(
              "mail-outcomes:" + e.name(),
              Definition.Subscription.of(
                      subscriptionCode(e.name()),
                      "Mail outcomes (" + e.name() + ")",
                      receiversPath + "/dispatch/" + e.name(),
                      MailOutcome.EVENT_TYPES.toArray(String[]::new))
                  .withDescription(
                      "The platform's mail outcome events for this application's mails, delivered to its named dispatch endpoint '"
                          + e.name()
                          + "'.")));
    }
    return out;
  }
}
