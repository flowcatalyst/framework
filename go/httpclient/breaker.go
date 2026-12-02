package httpclient

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

// CircuitBreakerPolicy says when a service's circuit breaker opens and closes (resilience contract
// section 1.2). Build it from [DefaultCircuitBreaker] and change fields, or write all of them;
// [NoCircuitBreaker] turns the breaker off. A value out of range is an error from [Engine.Service].
type CircuitBreakerPolicy struct {
	// FailureRateThreshold trips the breaker when this share of the window's attempts failed,
	// 1 to 100 percent (default 50).
	FailureRateThreshold int
	// MinimumAttempts is the fewest attempts in the window the breaker judges, 1 to 1000
	// (default 10).
	MinimumAttempts int
	// WindowSize is how many outcomes the window keeps, MinimumAttempts to 1000 (default 50).
	WindowSize int
	// WindowAge ignores outcomes older than this, 1s to 1h (default 60s).
	WindowAge time.Duration
	// OpenDuration is the first open period, 100ms to 1h (default 10s).
	OpenDuration time.Duration
	// MaxOpenDuration caps the open period, which doubles on each re-open without a close in
	// between: OpenDuration to 1h (default 2m).
	MaxOpenDuration time.Duration
	// HalfOpenProbes is the probes in flight at once while half-open, 1 to 100 (default 1).
	HalfOpenProbes int
	// SuccessesToClose is the probe successes that close the breaker, 1 to 100 (default 3).
	SuccessesToClose int
	// FailureStatuses are the response statuses that count as failures, each 500 to 599 (default
	// 500, 502, 503, 504).
	FailureStatuses []int

	off bool
}

// DefaultCircuitBreaker is the contract's defaults: 50% of at least 10 attempts of the last 50
// within 60s, open for 10s doubling to 2m, one probe at a time, three successes to close, on 500,
// 502, 503 and 504.
func DefaultCircuitBreaker() CircuitBreakerPolicy {
	return CircuitBreakerPolicy{
		FailureRateThreshold: 50, MinimumAttempts: 10, WindowSize: 50, WindowAge: time.Minute,
		OpenDuration: 10 * time.Second, MaxOpenDuration: 2 * time.Minute,
		HalfOpenProbes: 1, SuccessesToClose: 3, FailureStatuses: []int{500, 502, 503, 504},
	}
}

// NoCircuitBreaker turns the breaker off; it is the default of the library's [Engine.Service].
func NoCircuitBreaker() CircuitBreakerPolicy { return CircuitBreakerPolicy{off: true} }

// Enabled reports whether the policy has a breaker (it is not [NoCircuitBreaker]).
func (p CircuitBreakerPolicy) Enabled() bool { return !p.off }

// Validate checks the ranges.
func (p CircuitBreakerPolicy) Validate() error {
	if p.off {
		return nil
	}
	switch {
	case p.FailureRateThreshold < 1 || p.FailureRateThreshold > 100:
		return fmt.Errorf("circuit breaker failureRateThreshold must be 1 to 100, was %d", p.FailureRateThreshold)
	case p.MinimumAttempts < 1 || p.MinimumAttempts > 1000:
		return fmt.Errorf("circuit breaker minimumAttempts must be 1 to 1000, was %d", p.MinimumAttempts)
	case p.WindowSize < p.MinimumAttempts || p.WindowSize > 1000:
		return fmt.Errorf("circuit breaker windowSize must be minimumAttempts (%d) to 1000, was %d", p.MinimumAttempts, p.WindowSize)
	case p.WindowAge < time.Second || p.WindowAge > time.Hour:
		return fmt.Errorf("circuit breaker windowAge must be 1s to 1h, was %v", p.WindowAge)
	case p.OpenDuration < 100*time.Millisecond || p.OpenDuration > time.Hour:
		return fmt.Errorf("circuit breaker openDuration must be 100ms to 1h, was %v", p.OpenDuration)
	case p.MaxOpenDuration < p.OpenDuration || p.MaxOpenDuration > time.Hour:
		return fmt.Errorf("circuit breaker maxOpenDuration must be openDuration (%v) to 1h, was %v", p.OpenDuration, p.MaxOpenDuration)
	case p.HalfOpenProbes < 1 || p.HalfOpenProbes > 100:
		return fmt.Errorf("circuit breaker halfOpenProbes must be 1 to 100, was %d", p.HalfOpenProbes)
	case p.SuccessesToClose < 1 || p.SuccessesToClose > 100:
		return fmt.Errorf("circuit breaker successesToClose must be 1 to 100, was %d", p.SuccessesToClose)
	}
	for _, s := range p.FailureStatuses {
		if s < 500 || s > 599 {
			return fmt.Errorf("circuit breaker failureStatuses must be 500 to 599, was %d", s)
		}
	}
	return nil
}

// CircuitState is the state of a breaker.
type CircuitState int

// The states.
const (
	// CircuitClosed admits attempts and records their outcomes.
	CircuitClosed CircuitState = iota
	// CircuitOpen refuses attempts until the open period ends.
	CircuitOpen
	// CircuitHalfOpen admits a limited number of probes.
	CircuitHalfOpen
)

// String returns CLOSED, OPEN or HALF_OPEN.
func (s CircuitState) String() string {
	switch s {
	case CircuitClosed:
		return "CLOSED"
	case CircuitOpen:
		return "OPEN"
	case CircuitHalfOpen:
		return "HALF_OPEN"
	}
	return "UNKNOWN"
}

// CircuitChange is a state change of a breaker, as told to a [CircuitObserver].
type CircuitChange struct {
	// Service is the service's name.
	Service string
	// From and To are the states.
	From, To CircuitState
	// Attempts and Failures are the window's counts when the breaker opened (within WindowAge);
	// zero for other changes.
	Attempts, Failures int
	// OpenFor is the open period when the breaker opened; zero for other changes.
	OpenFor time.Duration
	// Reset is true for a change made by [Circuit.Reset].
	Reset bool
}

// CircuitObserver is told a breaker's state changes and refusals; the adapter records metrics,
// logs and the health check from it. Its methods are called outside the breaker's lock, so they
// may call [Circuit.State].
type CircuitObserver interface {
	CircuitChanged(CircuitChange)
	// CircuitRefused is told each refused attempt.
	CircuitRefused(service string)
}

// outcome is what an admitted attempt amounted to (section 1.3).
type outcome int

const (
	outcomeSuccess outcome = iota
	outcomeFailure
	outcomeNeutral
)

func (o outcome) String() string {
	switch o {
	case outcomeSuccess:
		return "success"
	case outcomeFailure:
		return "failure"
	case outcomeNeutral:
		return "neutral"
	}
	return "unknown"
}

// classify maps an attempt's result (a status, or the failure kind when status is 0) to its
// outcome (section 1.3).
func (p CircuitBreakerPolicy) classify(status int, kind Kind) outcome {
	if kind != 0 {
		switch kind {
		case KindConnect, KindTimeout, KindIO:
			return outcomeFailure
		case KindCanceled, KindClosed:
			return outcomeNeutral
		case KindResponseTooLarge, KindDecode, KindAuth, KindUnexpectedStatus, KindCircuitOpen:
			// RESPONSE_TOO_LARGE: the service answered; the others never reach an exchange's record
		}
		return outcomeSuccess
	}
	switch {
	case status == 429:
		return outcomeNeutral
	case slices.Contains(p.FailureStatuses, status):
		return outcomeFailure
	}
	return outcomeSuccess
}

type permit struct {
	gen   uint64
	probe bool
}

type windowEntry struct {
	at   time.Time
	fail bool
}

type breaker struct {
	service string
	policy  CircuitBreakerPolicy
	now     func() time.Time
	obs     CircuitObserver

	mu        sync.Mutex
	state     CircuitState
	gen       uint64
	openUntil time.Time
	opens     int
	probes    int // probes in flight (half-open)
	successes int // probe successes (half-open)
	window    []windowEntry
}

func newBreaker(service string, p CircuitBreakerPolicy, now func() time.Time, obs CircuitObserver) *breaker {
	return &breaker{service: service, policy: p, now: now, obs: obs}
}

// acquire asks to make an attempt: a permit, or (ok false) a refusal with the wait until the next
// probe when it is known.
func (b *breaker) acquire() (pm permit, ok bool, wait time.Duration, waitKnown bool) {
	var changes []CircuitChange
	b.mu.Lock()
	now := b.now()
	if b.state == CircuitOpen && !now.Before(b.openUntil) {
		changes = append(changes, b.transition(CircuitHalfOpen))
	}
	switch b.state {
	case CircuitClosed:
		pm, ok = permit{gen: b.gen}, true
	case CircuitOpen:
		wait, waitKnown = b.openUntil.Sub(now), true
	case CircuitHalfOpen:
		if b.probes < b.policy.HalfOpenProbes {
			b.probes++
			pm, ok = permit{gen: b.gen, probe: true}, true
		}
	}
	b.mu.Unlock()
	b.tell(changes)
	if !ok && b.obs != nil {
		b.obs.CircuitRefused(b.service)
	}
	return pm, ok, wait, waitKnown
}

// record tells the outcome of an admitted attempt.
func (b *breaker) record(pm permit, o outcome) {
	var changes []CircuitChange
	b.mu.Lock()
	now := b.now()
	switch {
	case pm.gen != b.gen:
		// an earlier generation: ignored (its probe slot, if any, was cleared with the state)
	case pm.probe && b.state == CircuitHalfOpen:
		b.probes--
		switch o {
		case outcomeSuccess:
			b.successes++
			if b.successes >= b.policy.SuccessesToClose {
				changes = append(changes, b.closeBreaker())
			}
		case outcomeFailure:
			changes = append(changes, b.open(now, 0, 0))
		case outcomeNeutral:
			// the slot is released, nothing else
		}
	case !pm.probe && b.state == CircuitClosed && o != outcomeNeutral:
		b.window = append(b.window, windowEntry{at: now, fail: o == outcomeFailure})
		if len(b.window) > b.policy.WindowSize {
			b.window = b.window[len(b.window)-b.policy.WindowSize:]
		}
		if o == outcomeFailure {
			count, failures := 0, 0
			for _, e := range b.window {
				if e.at.After(now.Add(-b.policy.WindowAge)) {
					count++
					if e.fail {
						failures++
					}
				}
			}
			if count >= b.policy.MinimumAttempts && failures*100 >= b.policy.FailureRateThreshold*count {
				changes = append(changes, b.open(now, count, failures))
			}
		}
	}
	b.mu.Unlock()
	b.tell(changes)
}

// open and closeBreaker run under the lock.
func (b *breaker) open(now time.Time, attempts, failures int) CircuitChange {
	b.opens++
	d := b.policy.OpenDuration
	for i := 1; i < b.opens && d < b.policy.MaxOpenDuration; i++ {
		d *= 2
	}
	d = min(d, b.policy.MaxOpenDuration)
	b.openUntil = now.Add(d)
	b.window = nil
	c := b.transition(CircuitOpen)
	c.Attempts, c.Failures, c.OpenFor = attempts, failures, d
	return c
}

func (b *breaker) closeBreaker() CircuitChange {
	b.opens = 0
	b.window = nil
	return b.transition(CircuitClosed)
}

func (b *breaker) transition(to CircuitState) CircuitChange {
	c := CircuitChange{Service: b.service, From: b.state, To: to}
	b.state = to
	b.gen++
	b.probes, b.successes = 0, 0
	return c
}

func (b *breaker) tell(cs []CircuitChange) {
	if b.obs == nil {
		return
	}
	for _, c := range cs {
		b.obs.CircuitChanged(c)
	}
}

func (b *breaker) currentState() CircuitState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

func (b *breaker) reset() {
	b.mu.Lock()
	from := b.state
	b.opens = 0
	b.window = nil
	b.openUntil = time.Time{}
	c := b.transition(CircuitClosed)
	b.mu.Unlock()
	if from != CircuitClosed {
		c.Reset = true
		b.tell([]CircuitChange{c})
	}
}

// Circuit is a service's breaker as seen by an operator or a test. With no breaker (the default
// of the library) it is always [CircuitClosed] and Reset does nothing.
type Circuit struct{ b *breaker }

// Enabled reports whether the service has a breaker (its policy is not [NoCircuitBreaker]).
func (c Circuit) Enabled() bool { return c.b != nil }

// State returns the breaker's state. An open breaker stays OPEN until the next attempt finds its
// open period over.
func (c Circuit) State() CircuitState {
	if c.b == nil {
		return CircuitClosed
	}
	return c.b.currentState()
}

// Reset returns the breaker to CLOSED with its window and open count cleared and a new
// generation, so a permit issued before is ignored. For operators and tests; nothing in the
// framework calls it.
func (c Circuit) Reset() {
	if c.b != nil {
		c.b.reset()
	}
}
