// Package longruntest stands in for the platform in an application's tests of its long-running
// operations: it reads the dispatch jobs of runs from the outbox and delivers them to the module in
// process, the way the platform delivers them to the named dispatch endpoint. It is test support:
// in production the platform delivers the jobs, and nothing in a service polls the outbox for them.
//
//	platform := longruntest.New(runs, db, clock)
//	// ... run the use case that starts a run ...
//	n, err := platform.Run(ctx) // deliver every job that is due, and the jobs those write
package longruntest

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flowcatalyst/framework/go/database"
	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/longrun"
)

// ServicePrincipal is the principal the deliveries run as: the stand-in for the application's
// service account.
const ServicePrincipal = "svc_longruntest"

// maxDeliveries bounds one [Platform.Run]: a run that never ends is a failed test, not a hung one.
const maxDeliveries = 10_000

// Job is a dispatch job of a run as it lies in the outbox.
type Job struct {
	// ID is the job's id (the outbox row's).
	ID string
	// Code is the job's code, {application}:long-run:{kind}; TargetURL where it is delivered.
	Code, TargetURL string
	// Client is the client the job names.
	Client fw.ClientID
	// Delivery is the job's payload.
	Delivery longrun.Delivery
	// ScheduledFor is when the job may first be delivered; zero for at once.
	ScheduledFor time.Time
	// MessageGroup is the job's message group, "" for none.
	MessageGroup string
}

// Platform delivers the jobs of runs from one database's outbox to one module.
type Platform struct {
	runs  *longrun.Runs
	db    *database.DB
	clock fw.Clock
	// done are the acknowledged jobs; notBefore the deferred ones and when they are due again.
	done      map[string]bool
	notBefore map[string]time.Time
}

// New makes a stand-in that delivers to runs the jobs found in db's outbox. clock is the
// application's clock: a job with a scheduled time is delivered once the clock has reached it.
func New(runs *longrun.Runs, db *database.DB, clock fw.Clock) *Platform {
	return &Platform{runs: runs, db: db, clock: clock, done: map[string]bool{}, notBefore: map[string]time.Time{}}
}

type item struct {
	Code         string `json:"code"`
	TargetURL    string `json:"targetUrl"`
	Payload      string `json:"payload"`
	ClientCode   string `json:"clientCode"`
	MessageGroup string `json:"messageGroup"`
	ScheduledFor string `json:"scheduledFor"`
}

// Jobs returns the jobs of runs in the outbox that have not been acknowledged, in the order they
// were written.
func (p *Platform) Jobs(ctx context.Context) ([]Job, error) {
	rows, err := p.db.Pool().Query(ctx, "SELECT id, payload FROM outbox_messages WHERE type = 'DISPATCH_JOB' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var id, payload string
		if err := rows.Scan(&id, &payload); err != nil {
			return nil, err
		}
		if p.done[id] {
			continue
		}
		var it item
		if err := json.Unmarshal([]byte(payload), &it); err != nil {
			return nil, fmt.Errorf("longruntest: outbox row %s: %w", id, err)
		}
		if !strings.HasSuffix(it.TargetURL, "/dispatch/"+longrun.EndpointName) {
			continue
		}
		job := Job{ID: id, Code: it.Code, TargetURL: it.TargetURL, MessageGroup: it.MessageGroup}
		if job.Client, err = fw.ParseClientID(it.ClientCode); err != nil {
			return nil, fmt.Errorf("longruntest: outbox row %s names no client: %w", id, err)
		}
		if err := json.Unmarshal([]byte(it.Payload), &job.Delivery); err != nil {
			return nil, fmt.Errorf("longruntest: outbox row %s: the payload: %w", id, err)
		}
		if it.ScheduledFor != "" {
			if job.ScheduledFor, err = time.Parse(time.RFC3339Nano, it.ScheduledFor); err != nil {
				return nil, fmt.Errorf("longruntest: outbox row %s: scheduledFor: %w", id, err)
			}
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

// Context is the Context a delivery of job runs with: the job's client and the service principal.
func (p *Platform) Context(job Job) fw.Context {
	return fw.ServiceContextFor(job.Client, fw.MustPrincipalID(ServicePrincipal))
}

// Deliver delivers one job to the module, whether or not it is due, and returns what the module
// answered. An acknowledged job is not listed by [Platform.Jobs] again; a deferred one is due again
// after the wait; after an error (a 503 in production) the job stays as it was, to be delivered
// again.
func (p *Platform) Deliver(ctx context.Context, job Job) (longrun.Disposition, error) {
	out, err := p.runs.Deliver(ctx, p.Context(job), job.Delivery)
	if err != nil {
		return out, err
	}
	if out.RetryIn > 0 {
		p.notBefore[job.ID] = p.clock.Now().Add(out.RetryIn)
		return out, nil
	}
	p.done[job.ID] = true
	return out, nil
}

// Run delivers every job that is due by the clock, in the order written, and the jobs those
// deliveries write, until none is due. It returns how many deliveries it made. A job scheduled for
// later (a retry after its backoff, the timer of a time limit) stays in the outbox until the clock
// is moved past its time and Run is called again.
func (p *Platform) Run(ctx context.Context) (int, error) {
	n := 0
	for n < maxDeliveries {
		jobs, err := p.Jobs(ctx)
		if err != nil {
			return n, err
		}
		now := p.clock.Now()
		var due *Job
		for i := range jobs {
			j := &jobs[i]
			if j.ScheduledFor.After(now) || p.notBefore[j.ID].After(now) {
				continue
			}
			due = j
			break
		}
		if due == nil {
			return n, nil
		}
		if _, err := p.Deliver(ctx, *due); err != nil {
			return n, err
		}
		n++
	}
	return n, errors.New("longruntest: the runs did not come to rest: a step keeps continuing, or a job is deferred without end")
}
