// Package jobrows reads dispatch jobs from the rows of the outbox, for what delivers them without
// the platform: the stand-ins of packages longruntest and clientlifecycletest (tests) and the
// long-run module's local driver (APP_ENV local or test). In production the platform's outbox processor
// reads these rows and nothing in a service does.
package jobrows

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Querier is what the rows are read with: a pool or a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Job is one dispatch job as it lies in the outbox: the fields of the platform's batch item that a
// delivery needs.
type Job struct {
	// ID is the outbox row's id, which is the job's id.
	ID string
	// Code is the job's code; TargetURL where it is delivered.
	Code, TargetURL string
	// ClientCode is the client the job names; CorrelationID the correlation id it carries.
	ClientCode, CorrelationID string
	// Payload is the job's payload, a JSON text.
	Payload string
	// MessageGroup is the job's message group, "" for none.
	MessageGroup string
	// ScheduledFor is when the job may first be delivered; zero for at once.
	ScheduledFor time.Time
}

// item is the part of the platform's batch item that is read back.
type item struct {
	Code          string `json:"code"`
	TargetURL     string `json:"targetUrl"`
	Payload       string `json:"payload"`
	CorrelationID string `json:"correlationId"`
	ClientCode    string `json:"clientCode"`
	MessageGroup  string `json:"messageGroup"`
	ScheduledFor  string `json:"scheduledFor"`
}

const (
	selectAll     = "SELECT id, payload FROM outbox_messages WHERE type = 'DISPATCH_JOB' ORDER BY id"
	selectPending = "SELECT id, payload FROM outbox_messages WHERE type = 'DISPATCH_JOB' AND status = 0 ORDER BY id"
)

// Read returns the dispatch jobs in the outbox whose target keep accepts, in the order they were
// written. With pendingOnly it reads only the rows nothing has handled yet (status 0).
func Read(ctx context.Context, q Querier, pendingOnly bool, keep func(targetURL string) bool) ([]Job, error) {
	query := selectAll
	if pendingOnly {
		query = selectPending
	}
	rows, err := q.Query(ctx, query)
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
		var it item
		if err := json.Unmarshal([]byte(payload), &it); err != nil {
			return nil, fmt.Errorf("outbox row %s: %w", id, err)
		}
		if !keep(it.TargetURL) {
			continue
		}
		job := Job{
			ID: id, Code: it.Code, TargetURL: it.TargetURL, ClientCode: it.ClientCode,
			CorrelationID: it.CorrelationID, Payload: it.Payload, MessageGroup: it.MessageGroup,
		}
		if it.ScheduledFor != "" {
			if job.ScheduledFor, err = time.Parse(time.RFC3339Nano, it.ScheduledFor); err != nil {
				return nil, fmt.Errorf("outbox row %s: scheduledFor: %w", id, err)
			}
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

// Due returns the first job that may be delivered at now: one that is not scheduled for later and
// that notBefore (the jobs a delivery put off, and until when) does not hold back.
func Due(jobs []Job, now time.Time, notBefore map[string]time.Time) (Job, bool) {
	for _, j := range jobs {
		if j.ScheduledFor.After(now) || notBefore[j.ID].After(now) {
			continue
		}
		return j, true
	}
	return Job{}, false
}
