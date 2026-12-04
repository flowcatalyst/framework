package io.flowcatalyst.framework.usecase;

import java.util.ArrayList;
import java.util.List;

/**
 * A step a framework module adds to a plan ({@link Plan#andStep}): an outbox row of a type the
 * module owns, a function run after the commit, or several of these given as one (write-path
 * contract section 7, amendments 2026-12-04). None of them is an event, an aggregate or an append:
 * a module step is never the audit row's subject and never the use case's result, and a plan still
 * needs its event.
 *
 * <p>It is the modules' seam (metering's usage record, mail's row and its report). An application
 * adds the step a module hands it and never makes one itself: its own rows are aggregates or
 * appends, and its after-commit work is a receiver of the event.
 */
public sealed interface ModuleStep permits ModuleStep.Item, ModuleStep.AfterCommit, ModuleStep.Group {

  /**
   * Writes an outbox row in the attempt's transaction, in plan order, for the {@code Context}'s
   * client, with no message group and the trace context in {@code headers}. A malformed item fails
   * the run as {@code INTERNAL} / {@code INVALID_OUTBOX_ITEM}, logged as a bug, before the
   * transaction begins; a failure to write it is {@code INTERNAL} / {@code OUTBOX}.
   *
   * @param item the row
   * @param written called once the row is written in the attempt's transaction (before the commit)
   */
  record Item(OutboxItem item, Runnable written) implements ModuleStep {}

  /**
   * Writes nothing; its function runs once after the run's transaction commits, in plan order with
   * the other such steps, before {@code run} returns, while the run's span is bound (so a line
   * logged in it carries {@code trace_id} and {@code span_id}). It runs for the attempt that
   * committed only: never for an attempt a conflict discarded, never when the run fails. In a joined
   * run it runs when the run's savepoint is released, and the caller's transaction may still roll
   * back afterwards. An exception it throws is logged at ERROR and the run stays committed.
   *
   * @param fn the function
   */
  record AfterCommit(Runnable fn) implements ModuleStep {}

  /**
   * Several steps given as one, put in its place in order by {@link Plan#andStep}, so a module whose
   * one thing needs two steps (a mail: its row, then its report) hands the caller one value.
   *
   * @param steps the steps, in order
   */
  record Group(List<ModuleStep> steps) implements ModuleStep {

    /** Copies the list; a null step is refused. */
    public Group {
      steps = List.copyOf(steps);
    }
  }

  /**
   * The step that writes {@code item}.
   *
   * @param item the row
   * @param written called once it is written in the attempt's transaction
   * @return the step
   */
  static ModuleStep item(OutboxItem item, Runnable written) {
    return new Item(item, written);
  }

  /**
   * The step that writes {@code item}, with nothing to call once it is written.
   *
   * @param item the row
   * @return the step
   */
  static ModuleStep item(OutboxItem item) {
    return new Item(item, () -> {});
  }

  /**
   * The step that runs {@code fn} after the commit.
   *
   * @param fn the function
   * @return the step
   */
  static ModuleStep afterCommit(Runnable fn) {
    return new AfterCommit(fn);
  }

  /**
   * One step that stands for {@code steps}, in order.
   *
   * @param steps the steps
   * @return the group
   */
  static ModuleStep steps(ModuleStep... steps) {
    return new Group(List.of(steps));
  }

  /**
   * The steps this one stands for: itself, or a group's steps, groups opened in order.
   *
   * @return the item and after-commit steps, in order
   */
  default List<ModuleStep> flatten() {
    List<ModuleStep> into = new ArrayList<>();
    flattenInto(this, into);
    return into;
  }

  private static void flattenInto(ModuleStep step, List<ModuleStep> into) {
    if (step instanceof Group group) {
      for (ModuleStep s : group.steps()) {
        flattenInto(s, into);
      }
    } else {
      into.add(step);
    }
  }
}
