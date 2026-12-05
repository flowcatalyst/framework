package io.flowcatalyst.framework.mail;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Ids;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Database;
import io.flowcatalyst.framework.metrics.Counter;
import io.flowcatalyst.framework.usecase.ModuleStep;
import io.flowcatalyst.framework.usecase.OutboxItem;
import io.flowcatalyst.framework.usecase.OutboxWriter;
import io.flowcatalyst.framework.usecase.Tx;
import java.nio.charset.StandardCharsets;
import java.sql.Connection;
import java.sql.SQLException;
import java.time.Duration;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.regex.Pattern;
import java.util.stream.Collectors;
import javax.sql.DataSource;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.slf4j.spi.LoggingEventBuilder;

/**
 * The built mail module: the plan step of a use case's mail ({@link #mail}) and sending outside a use
 * case ({@link #send}, {@link #sendAlone}).
 */
public final class Mails {

  /** The module's id; it claims the configuration component {@code mail}. */
  public static final String ID = "mail";

  /** The values of {@code mail.driver}. */
  public enum Driver {
    /** A {@code MAIL} row of the outbox, written with the change; the platform sends it. */
    PLATFORM,
    /**
     * Nothing is written and nothing is sent: each message is logged once the run commits (its id,
     * type, client, recipients, subject and text body; the HTML body's length only), so a developer
     * can read a sign-in link from the console. Refused unless {@code APP_ENV} is local or test.
     */
    LOG
  }

  /** {@code mail.driver}; unset, it is {@code log} when {@code APP_ENV} is local or test, otherwise {@code platform}. */
  public static final Setting<Driver> DRIVER =
      Setting.enumOf("mail.driver", List.of(Driver.values()))
          .describedAs(
              "How mail is sent: platform (a MAIL row of the outbox, sent by the platform) or log (nothing is sent, each message is logged; only when APP_ENV is local or test). Default: log when APP_ENV is local or test, otherwise platform.");

  /**
   * Hands the declared types to what sends them to the platform's sync ({@code PlatformMail.sync()}
   * in {@code framework-flowcatalyst}).
   */
  @FunctionalInterface
  public interface Sync {

    /**
     * Called once while declaring, with the declared types in order.
     *
     * @param declarer the declarer for the mail module
     * @param types the declared types
     */
    void register(Declarer declarer, List<MailType> types);
  }

  private static final Logger LOG = LoggerFactory.getLogger(Mails.class);
  private static final Pattern CODE = Pattern.compile("[a-z][a-z0-9-]*(:[a-z][a-z0-9-]*){3}");

  /** Declared mail message types returned by {@link #declare(FwApp, MailType...)}. */
  public record Declared(List<MailType> types) {}

  /** Declares {@code mail.driver} and the application's message types. */
  public static Declared declare(FwApp app, MailType... types) {
    return declare(app, List.of(types));
  }

  /** Declares {@code mail.driver} and the application's message types. */
  public static Declared declare(FwApp app, List<MailType> types) {
    return declare(app, types, null);
  }

  /** Declares {@code mail.driver}, the application's message types, and an optional platform sync. */
  public static Declared declare(FwApp app, List<MailType> types, @Nullable Sync sync) {
    Declarer d = app.module(ID);
    d.claimComponent(ID);
    d.declare(DRIVER);
    for (MailType t : types) {
      t.markDeclared();
    }
    List<MailType> copy = List.copyOf(types);
    if (sync != null) {
      sync.register(d, copy);
    }
    return new Declared(copy);
  }

  /** Builds {@link Mails} using the configured driver (log or platform outbox). */
  public static Mails build(
      Boot boot,
      Declared declared,
      @Nullable Database database,
      @Nullable OutboxWriter outbox) {
    Config config = boot.config();
    List<Problem> problems = new ArrayList<>();
    String env = config.environment();
    boolean local = env.equals("local") || env.equals("test");
    Driver driver =
        config.find(DRIVER).orElse(local ? Driver.LOG : Driver.PLATFORM);
    if (driver == Driver.LOG && !local) {
      problems.add(
          Problem.of(
              ID,
              DRIVER.key(),
              "log is allowed only when APP_ENV is local or test (it is '"
                  + env
                  + "'): a deployed service must not print mail to its log and send nothing"));
    }
    DataSource dataSource = database == null ? null : database.dataSource();
    if (driver == Driver.PLATFORM && (outbox == null || dataSource == null)) {
      problems.add(
          Problem.of(
              ID,
              DRIVER.key(),
              "platform writes MAIL rows to the outbox: pass both Database and OutboxWriter to Mails.build"));
    }
    String appName = boot.appName();
    Set<String> seen = new HashSet<>();
    for (MailType t : declared.types()) {
      String prob = checkMailType(t, appName);
      if (prob != null) {
        problems.add(Problem.of(ID, "type " + t.code(), prob));
        continue;
      }
      if (!seen.add(t.code())) {
        problems.add(
            Problem.of(ID, "type " + t.code(), "two message types have the code '" + t.code() + "'"));
      }
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    Counter counter =
        boot.metrics()
            .counter(
                "fw_mail_messages_total",
                "Mails written, by message type (the log driver counts too).",
                "type");
    if (driver == Driver.LOG) {
      LOG.info("mail: mail.driver is log: no mail is sent, each message is logged");
    }
    return new Mails(driver, boot.ids(), counter, outbox, dataSource, declared.types());
  }

  private static @Nullable String checkMailType(MailType t, String application) {
    if (!CODE.matcher(t.code()).matches()) {
      return "the code must be {application}:{subdomain}:{aggregate}:{message}, four segments matching [a-z][a-z0-9-]*";
    }
    if (!t.code().substring(0, t.code().indexOf(':')).equals(application)) {
      return "the code must start with the application's code '" + application + "'";
    }
    if (t.name().isBlank()) {
      return "the name is blank";
    }
    Duration w = t.repeatWindow();
    if (w.isNegative() || w.compareTo(MailType.MAX_REPEAT_WINDOW) > 0) {
      return "the repeat window must be 0 (off) to 24h";
    }
    return null;
  }

  private final Driver driver;
  private final Ids ids;
  private final Counter count;
  private final @Nullable OutboxWriter outbox;
  private final @Nullable DataSource dataSource;
  private final List<MailType> types;

  Mails(
      Driver driver,
      Ids ids,
      Counter count,
      @Nullable OutboxWriter outbox,
      @Nullable DataSource dataSource,
      List<MailType> types) {
    this.driver = driver;
    this.ids = ids;
    this.count = count;
    this.outbox = outbox;
    this.dataSource = dataSource;
    this.types = List.copyOf(types);
  }

  /**
   * The configured driver.
   *
   * @return the driver
   */
  public Driver driver() {
    return driver;
  }

  /**
   * The declared message types, in the order given.
   *
   * @return the types
   */
  public List<MailType> types() {
    return types;
  }

  /**
   * The plan step that sends {@code mail} with the use case's change (mail contract section 4), for
   * the context's client: add it to the plan with {@code plan.andStep(...)}. With the platform driver
   * it writes the {@code MAIL} row in the run's transaction, so the platform sends the mail only if
   * the change commits; with the log driver it writes nothing. Either way the mail is counted ({@code
   * fw_mail_messages_total{type}}) and logged once the run commits: never for an attempt a conflict
   * discarded, never for a run that failed.
   *
   * <p>The message id is made here, so call it in {@code execute}, once per mail: a retried attempt
   * runs {@code execute} again and gets a new id for a row of its own. Correlate outcomes by the
   * reference, not by the id.
   *
   * @param context who is acting, for which client (the platform's context names no client)
   * @param mail the message
   * @return the plan step
   */
  public ModuleStep mail(Context context, Mail mail) {
    String id = ids.generate();
    ModuleStep report = ModuleStep.afterCommit(() -> counted(context, id, mail));
    if (driver == Driver.LOG) {
      return report;
    }
    return ModuleStep.steps(ModuleStep.item(item(context, id, mail)), report);
  }

  /**
   * Writes a mail in a transaction the caller owns (mail contract section 4), for the context's
   * client: with the platform driver a {@code MAIL} row, sent by the platform only if the
   * transaction commits. For a receiver that only notifies; a use case adds {@link #mail}'s step to
   * its plan instead. It is counted and logged when it is written, since the module cannot see the
   * caller's commit.
   *
   * @param tx the caller's transaction
   * @param context who is acting, for which client
   * @param mail the message
   * @throws SQLException on a database error
   */
  public void send(Tx tx, Context context, Mail mail) throws SQLException {
    String id = ids.generate();
    OutboxWriter w = outbox;
    if (driver == Driver.PLATFORM && w != null) {
      w.writeItem(tx, context, item(context, id, mail));
    }
    counted(context, id, mail);
  }

  /**
   * {@link #send} in a transaction of its own on the default database instance (with the log driver,
   * no transaction: nothing is written). It is counted and logged once that commits.
   *
   * @param context who is acting, for which client
   * @param mail the message
   * @throws SQLException on a database error
   */
  public void sendAlone(Context context, Mail mail) throws SQLException {
    String id = ids.generate();
    OutboxWriter w = outbox;
    DataSource ds = dataSource;
    if (driver == Driver.PLATFORM && w != null && ds != null) {
      try (Connection connection = ds.getConnection()) {
        connection.setAutoCommit(false);
        connection.setTransactionIsolation(Connection.TRANSACTION_READ_COMMITTED);
        try {
          w.writeItem(Tx.of(connection), context, item(context, id, mail));
          connection.commit();
        } catch (SQLException | RuntimeException e) {
          connection.rollback();
          throw e;
        }
      }
    }
    counted(context, id, mail);
  }

  private static OutboxItem item(Context context, String id, Mail mail) {
    return new OutboxItem(OutboxItem.Type.MAIL, id, mail.item(context, id));
  }

  /**
   * Counts a mail and logs its one INFO line: the id, type, client and recipient count with the
   * platform driver (never an address, the subject or a body), and the whole message but the HTML
   * body with the log driver (mail contract sections 6 and 10).
   */
  private void counted(Context context, String id, Mail mail) {
    String code = mail.type().code();
    count.labels(code).inc();
    LoggingEventBuilder line =
        LOG.atInfo().addKeyValue("mail_id", id).addKeyValue("mail_type", code).addKeyValue("client", context.client().value());
    if (driver != Driver.LOG) {
      line.addKeyValue("recipients", mail.recipients()).log("mail written to the outbox");
      return;
    }
    line = line.addKeyValue("to", addresses(mail.to()));
    if (!mail.cc().isEmpty()) {
      line = line.addKeyValue("cc", addresses(mail.cc()));
    }
    if (!mail.bcc().isEmpty()) {
      line = line.addKeyValue("bcc", addresses(mail.bcc()));
    }
    line.addKeyValue("subject", mail.subject())
        .addKeyValue("text", mail.text().orElse(""))
        .addKeyValue("html_bytes", mail.html().orElse("").getBytes(StandardCharsets.UTF_8).length)
        .log("mail not sent (mail.driver=log)");
  }

  private static String addresses(List<Address> list) {
    return list.stream().map(Address::address).collect(Collectors.joining(", "));
  }
}
