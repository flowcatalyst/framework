package metering_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/metering"
	"github.com/flowcatalyst/framework/go/usecase"
)

// Record (contract section 3): one USAGE row of the outbox, written in the use case's transaction,
// for the Context's client, at the clock's instant; nothing from a failed attempt.

func TestRecordWritesOneUsageRowWithTheChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOptions{})
	d := e.define(t, func(_ context.Context, cx fw.Context, id string) (*usecase.Plan[shipmentEvent], error) {
		rec, err := e.meters.Record(cx, dispatched, 1, metering.Reference(id))
		if err != nil {
			return nil, err
		}
		pages, err := e.meters.Record(cx, rendered, 12)
		if err != nil {
			return nil, err
		}
		return usecase.NewPlan(e.dispatched(cx, id), usecase.Insert(usecase.NewFresh(cx, shipment{id: id}), shipmentRepo{}), rec, pages), nil
	})
	if _, err := d.Run(t.Context(), e.cx, "shp_1"); err != nil {
		t.Fatal(err)
	}
	got := e.recorded(t)
	if len(got) != 2 {
		t.Fatalf("usage rows %+v, want 2", got)
	}
	u := got[0]
	if u.Meter != dispatched.Code() || u.Quantity != 1 || !u.OccurredAt.Equal(testNow) || u.ClientCode != "acme" ||
		u.CorrelationID != "corr-1" || u.Reference != "shp_1" || u.Client != "acme" || len(u.ID) != 13 {
		t.Errorf("row %+v", u)
	}
	want := `{"id":"` + u.ID + `","meter":"orders:fulfilment:shipment:dispatched","quantity":1,"occurredAt":"2026-12-04T10:15:30.120Z",` +
		`"clientCode":"acme","correlationId":"corr-1","reference":"shp_1"}`
	if u.Payload != want {
		t.Errorf("payload\n got %s\nwant %s", u.Payload, want)
	}
	if !strings.HasSuffix(got[1].Payload, `"correlationId":"corr-1"}`) || got[1].Quantity != 12 {
		t.Errorf("a record without a reference: %s", got[1].Payload)
	}
	var group *string
	if err := e.db.Pool().QueryRow(t.Context(), "SELECT message_group FROM outbox_messages WHERE id = $1", u.ID).Scan(&group); err != nil || group != nil {
		t.Errorf("message group %v (%v), want none", group, err)
	}
	if n := e.counter("fw_usage_recorded_total", dispatched.Code()); n != 1 {
		t.Errorf("fw_usage_recorded_total{meter=dispatched} = %v, want 1", n)
	}
}

func TestRecordOfAFailedAttemptIsNeverWritten(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOptions{})
	d := e.define(t, func(_ context.Context, cx fw.Context, id string) (*usecase.Plan[shipmentEvent], error) {
		rec, err := e.meters.Record(cx, dispatched, 1)
		if err != nil {
			return nil, err
		}
		// the usage is written first, then the insert fails and the attempt rolls back
		return usecase.NewPlan(e.dispatched(cx, id), rec, usecase.Insert(usecase.NewFresh(cx, shipment{id: id}), shipmentRepo{insertErr: errors.New("disk full")})), nil
	})
	_, err := d.Run(t.Context(), e.cx, "shp_2")
	if ue, ok := usecase.AsError(err); !ok || ue.Kind() != usecase.KindInternal || ue.Code() != "PERSIST" {
		t.Fatalf("error %v, want INTERNAL / PERSIST", err)
	}
	if got := e.recorded(t); len(got) != 0 {
		t.Fatalf("a failed attempt recorded usage: %+v", got)
	}
}

// A usage record is neither an aggregate step nor an append: a plan of an event and a record is
// allowed, and the audit row names the event's subject.
func TestRecordWithoutAnAggregateStepIsAllowed(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOptions{})
	d := e.define(t, func(_ context.Context, cx fw.Context, id string) (*usecase.Plan[shipmentEvent], error) {
		rec, err := e.meters.Record(cx, rendered, 3)
		if err != nil {
			return nil, err
		}
		return usecase.NewPlan(e.dispatched(cx, id), rec), nil
	})
	if _, err := d.Run(t.Context(), e.cx, "shp_3"); err != nil {
		t.Fatal(err)
	}
	if got := e.recorded(t); len(got) != 1 || got[0].Quantity != 3 {
		t.Fatalf("usage %+v", got)
	}
}

func TestRecordRefusesWhatIsABug(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOptions{})
	undeclared := metering.NewMeter(dispatched.Code(), "count", "A second meter with the code of a declared one", "")
	for name, tc := range map[string]struct {
		cx    fw.Context
		meter metering.Meter
		qty   int64
		opts  []metering.RecordOption
		want  string
	}{
		"zero context":     {cx: fw.Context{}, meter: dispatched, qty: 1, want: "zero Context"},
		"platform context": {cx: fw.ContextFor(fw.PlatformClient), meter: dispatched, qty: 1, want: "always for a client"},
		"zero meter":       {cx: e.cx, qty: 1, want: "zero Meter"},
		"undeclared meter": {cx: e.cx, meter: undeclared, qty: 1, want: "not given to metering.Declare"},
		"zero":             {cx: e.cx, meter: dispatched, qty: 0, want: "from 1 to 1000000000000"},
		"negative":         {cx: e.cx, meter: dispatched, qty: -5, want: "from 1 to 1000000000000"},
		"over the bound":   {cx: e.cx, meter: dispatched, qty: 1_000_000_000_001, want: "from 1 to 1000000000000"},
		"long reference":   {cx: e.cx, meter: dispatched, qty: 1, opts: []metering.RecordOption{metering.Reference(strings.Repeat("r", 201))}, want: "at most 200"},
		"long correlation": {cx: e.cx.WithCorrelation(fw.MustCorrelationID(strings.Repeat("c", 101))), meter: dispatched, qty: 1, want: "at most 100"},
	} {
		t.Run(name, func(t *testing.T) {
			step, err := e.meters.Record(tc.cx, tc.meter, tc.qty, tc.opts...)
			if err == nil || step != nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Record = %v, %v; want an error containing %q", step, err, tc.want)
			}
		})
	}
	// the bounds themselves are accepted
	if _, err := e.meters.Record(e.cx, dispatched, metering.MaxQuantity, metering.Reference(strings.Repeat("é", 200))); err != nil {
		t.Errorf("the largest quantity and a 200-character reference: %v", err)
	}
}

// An error from Record returned by Execute fails the run as INTERNAL / EXECUTE, logged as a bug,
// and writes nothing.
func TestARecordRefusedInExecuteFailsTheRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOptions{})
	d := e.define(t, func(_ context.Context, cx fw.Context, id string) (*usecase.Plan[shipmentEvent], error) {
		rec, err := e.meters.Record(cx, dispatched, 0)
		if err != nil {
			return nil, err
		}
		return usecase.NewPlan(e.dispatched(cx, id), rec), nil
	})
	_, err := d.Run(t.Context(), e.cx, "shp_4")
	if ue, ok := usecase.AsError(err); !ok || ue.Kind() != usecase.KindInternal || ue.Code() != "EXECUTE" {
		t.Fatalf("error %v, want INTERNAL / EXECUTE", err)
	}
	if n := len(e.recorded(t)); n != 0 {
		t.Fatalf("%d usage rows", n)
	}
}
