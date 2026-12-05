package io.flowcatalyst.framework.mail;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Ids;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.usecase.OutboxWriter;
import java.time.Duration;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.regex.Pattern;
import javax.sql.DataSource;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The mail module (mail contract sections 2 and 6): the setting {@code mail.driver}, the
 * application's message types, and {@link Mails}.
 *
 * <pre>{@code
 * App.builder()
 *     .name("orders")
 *     .module(new DatabaseModule())
 *     .module(new OutboxModule())
 *     .module(new UseCaseModule())
 *     .module(new FlowCatalystModule())
 *     .module(MailModule.builder()
 *         .type(INVOICE_ISSUED)
 *         .sync(PlatformMail.sync()) // framework-flowcatalyst: the types go to the platform's sync
 *         .build())
 * }</pre>
 *
 * <p>Start-up problems, reported together: a type code that is not four segments {@code
 * [a-z][a-z0-9-]*}, a first segment other than the application's name ({@code App.builder().name}),
 * two types with one code, a blank name, a repeat window outside 0 to 24 hours, the {@code log}
 * driver outside {@code APP_ENV} local and test, and the {@code platform} driver without {@code
 * OutboxModule} and {@code DatabaseModule}.
 */
public final class MailModule implements Module {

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
     * Called once while the module registers, with the declared types in order.
     *
     * @param app the application being built
     * @param types the declared types
     */
    void register(AppBuilder app, List<MailType> types);
  }

  private static final Logger LOG = LoggerFactory.getLogger(MailModule.class);

  private static final Pattern CODE = Pattern.compile("[a-z][a-z0-9-]*(:[a-z][a-z0-9-]*){3}");

  private final List<MailType> types;
  private final @Nullable Sync sync;

  private MailModule(Builder builder) {
    this.types = List.copyOf(builder.types);
    this.sync = builder.sync;
  }

  /**
   * A builder.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent(ID);
    app.declare(DRIVER);
    Sync s = sync;
    if (s != null) {
      s.register(app, types);
    }
    app.provide(Mails.class, this::build);
  }

  private Mails build(Lookup lookup) {
    Config config = lookup.get(Config.class);
    List<Problem> problems = new ArrayList<>();
    String env = config.environment();
    boolean local = env.equals("local") || env.equals("test");
    Driver driver = config.find(DRIVER).orElse(local ? Driver.LOG : Driver.PLATFORM);
    if (driver == Driver.LOG && !local) {
      problems.add(
          Problem.of(
              ID,
              DRIVER.key(),
              "log is allowed only when APP_ENV is local or test (it is '"
                  + env
                  + "'): a deployed service must not print mail to its log and send nothing"));
    }
    OutboxWriter outbox = null;
    DataSource dataSource = null;
    if (driver == Driver.PLATFORM) {
      try {
        outbox = lookup.get(OutboxWriter.class);
        dataSource = lookup.get(Databases.class).defaultInstance().dataSource();
      } catch (RuntimeException e) {
        problems.add(
            Problem.of(
                ID,
                DRIVER.key(),
                "platform writes MAIL rows to the outbox: it needs OutboxModule and DatabaseModule with a default instance"));
      }
    }
    problems.addAll(typeProblems(null));
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    var count = lookup.get(Metrics.class).counter("fw_mail_messages_total", "Mails written, by message type (the log driver counts too).", "type");
    if (driver == Driver.LOG) {
      LOG.info("mail: mail.driver is log: no mail is sent, each message is logged");
    }
    return new Mails(driver, lookup.get(Ids.class), count, outbox, dataSource, types);
  }

  /** The problems of the declared types; {@code application} checks the first segment when set. */
  List<Problem> typeProblems(@Nullable String application) {
    List<Problem> problems = new ArrayList<>();
    Set<String> seen = new HashSet<>();
    for (MailType t : types) {
      String problem = problem(t, application);
      if (problem != null) {
        problems.add(Problem.of(ID, "type " + t.code(), problem));
        continue;
      }
      if (!seen.add(t.code())) {
        problems.add(Problem.of(ID, "type " + t.code(), "two message types have the code '" + t.code() + "'"));
      }
    }
    return problems;
  }

  private static @Nullable String problem(MailType t, @Nullable String application) {
    if (!CODE.matcher(t.code()).matches()) {
      return "the code must be {application}:{subdomain}:{aggregate}:{message}, four segments matching [a-z][a-z0-9-]*";
    }
    if (application != null && !t.code().substring(0, t.code().indexOf(':')).equals(application)) {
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

  @Override
  public void boot(App app) {
    app.get(Mails.class);
    // the application's name is the first segment of every type's code
    String name = app.name().orElse(null);
    if (name != null) {
      List<Problem> problems = typeProblems(name);
      if (!problems.isEmpty()) {
        throw new StartupException(problems);
      }
    }
  }

  /** What the module works with; facts of code, not settings. */
  public static final class Builder {

    private final List<MailType> types = new ArrayList<>();
    private @Nullable Sync sync;

    private Builder() {}

    /**
     * Declares a message type. A message of a type that is not given here is refused when it is
     * built.
     *
     * @param type the type
     * @return this
     */
    public Builder type(MailType type) {
      type.markDeclared();
      types.add(type);
      return this;
    }

    /**
     * Sends the declared types to the platform's sync ({@code PlatformMail.sync()} in {@code
     * framework-flowcatalyst}), as the category {@code MAIL_TYPES} after the event types.
     *
     * @param sync the sync
     * @return this
     */
    public Builder sync(Sync sync) {
      this.sync = sync;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public MailModule build() {
      return new MailModule(this);
    }
  }
}
