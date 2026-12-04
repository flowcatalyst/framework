package io.flowcatalyst.framework.mail;

import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.Ids;
import io.flowcatalyst.framework.metrics.Counter;
import io.flowcatalyst.framework.usecase.ModuleStep;
import io.flowcatalyst.framework.usecase.OutboxItem;
import io.flowcatalyst.framework.usecase.OutboxWriter;
import io.flowcatalyst.framework.usecase.Tx;
import java.nio.charset.StandardCharsets;
import java.sql.Connection;
import java.sql.SQLException;
import java.util.List;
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

  private static final Logger LOG = LoggerFactory.getLogger(Mails.class);

  private final MailModule.Driver driver;
  private final Ids ids;
  private final Counter count;
  private final @Nullable OutboxWriter outbox;
  private final @Nullable DataSource dataSource;
  private final List<MailType> types;

  Mails(
      MailModule.Driver driver,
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
  public MailModule.Driver driver() {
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
    if (driver == MailModule.Driver.LOG) {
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
    if (driver == MailModule.Driver.PLATFORM && w != null) {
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
    if (driver == MailModule.Driver.PLATFORM && w != null && ds != null) {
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
    if (driver != MailModule.Driver.LOG) {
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
