package locks

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"
	"time"
)

// Funnel limits (resilience contract section 2a.1).
const (
	MinFunnelSlots = 1
	MaxFunnelSlots = 100
)

// slotSuffix is the reserved name suffix of a funnel slot: slot n of key K is K:slot:<n>.
const slotSuffix = ":slot:"

// FunnelSlotKey returns the lock key of slot n of the funnel on k: same scope, name
// <name>:slot:<n>. The name must still fit the 200-character limit with the suffix.
func FunnelSlotKey(k Key, n int) (Key, error) {
	if k.IsZero() {
		return Key{}, fmt.Errorf("%w: the zero Key", ErrInvalidArgument)
	}
	slot := k
	slot.name = k.name + slotSuffix + strconv.Itoa(n)
	if err := checkName(slot.name); err != nil {
		return Key{}, fmt.Errorf("%w: funnel slot name %q does not fit with its suffix", ErrInvalidArgument, slot.name)
	}
	return slot, nil
}

// checkFunnel validates slots and that the longest slot name (slots-1) fits.
func checkFunnel(k Key, slots int) error {
	if slots < MinFunnelSlots || slots > MaxFunnelSlots {
		return fmt.Errorf("%w: funnel slots must be from 1 to 100: %d", ErrInvalidArgument, slots)
	}
	_, err := FunnelSlotKey(k, slots-1)
	return err
}

// TryAcquireFunnel takes one of the funnel's slots once, without waiting: the slots of k (see
// [FunnelSlotKey]) are tried in turn from a random start, wrapping, and the first acquired wins
// (the lease's Key is the slot's key). All busy returns Busy; a store failure ends the try with
// that failure.
func (l *Lock) TryAcquireFunnel(ctx context.Context, k Key, slots int, lease time.Duration) (Acquisition, error) {
	if _, err := leaseMillis(lease); err != nil {
		return nil, err
	}
	if k.IsZero() {
		return nil, fmt.Errorf("%w: the zero Key", ErrInvalidArgument)
	}
	if err := checkFunnel(k, slots); err != nil {
		return nil, err
	}
	start := rand.IntN(slots) //nolint:gosec // slot spreading needs no cryptographic randomness
	for i := range slots {
		slot, err := FunnelSlotKey(k, (start+i)%slots)
		if err != nil {
			return nil, err
		}
		res, err := l.TryAcquire(ctx, slot, lease)
		if err != nil {
			return nil, err
		}
		if _, ok := res.(Acquired); ok {
			return res, nil
		}
	}
	return Busy{}, nil
}

// AcquireFunnel takes a slot, repeating the try with [Lock.Acquire]'s backoff until one is
// acquired or maxWait has passed (Busy). Waiters poll: there is no queue and no fairness.
func (l *Lock) AcquireFunnel(ctx context.Context, k Key, slots int, lease, maxWait time.Duration) (Acquisition, error) {
	if _, err := leaseMillis(lease); err != nil {
		return nil, err
	}
	if err := checkMaxWait(maxWait); err != nil {
		return nil, err
	}
	if k.IsZero() {
		return nil, fmt.Errorf("%w: the zero Key", ErrInvalidArgument)
	}
	if err := checkFunnel(k, slots); err != nil {
		return nil, err
	}
	return l.retryTry(ctx, k, maxWait, func() (Acquisition, error) { return l.TryAcquireFunnel(ctx, k, slots, lease) })
}

// WithFunnel runs action while holding one slot of the funnel on k, exactly as [With] does for
// a lock: acquire with a wait, refresh every lease/3, cancel the action's context on loss,
// release afterwards. The lease passed to the action is the slot's.
func WithFunnel[T any](ctx context.Context, l *Lock, k Key, slots int, lease, maxWait time.Duration,
	action func(ctx context.Context, lease Lease) (T, error),
) (WithResult[T], error) {
	acq, err := l.AcquireFunnel(ctx, k, slots, lease, maxWait)
	if err != nil {
		return WithResult[T]{}, err
	}
	a, ok := acq.(Acquired)
	if !ok {
		return WithResult[T]{Outcome: NotAcquired}, nil
	}
	return runHeld(ctx, l, a.Lease, lease, action)
}
