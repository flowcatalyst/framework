package io.flowcatalyst.framework.usecase;

import org.jspecify.annotations.Nullable;

/**
 * The outcome of running a use case. Expected outcomes never throw.
 *
 * @param <E> the result event type
 */
public sealed interface UseCaseResult<E extends DomainEvent> {

  /**
   * The plan was applied and committed.
   *
   * @param <E> the result event type
   * @param event the use case's result event
   */
  record Committed<E extends DomainEvent>(E event) implements UseCaseResult<E> {}

  /**
   * Validation and authorization succeeded, and Execute decided nothing needed to change. No
   * transaction was started and nothing was written.
   *
   * @param <E> the result event type
   * @param reason optional reason supplied to {@link Decision#noChange(String)}
   */
  record Unchanged<E extends DomainEvent>(@Nullable String reason) implements UseCaseResult<E> {
    public Unchanged() {
      this(null);
    }
  }

  /**
   * Nothing was written because the run failed or was refused.
   *
   * @param <E> the result event type
   * @param error why
   */
  record Failed<E extends DomainEvent>(UseCaseError error) implements UseCaseResult<E> {}
}
