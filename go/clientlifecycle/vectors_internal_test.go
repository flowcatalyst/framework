package clientlifecycle

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The vectors of conformance/client-lifecycle: the transition table (contract section 5) and the
// gate (section 8), run against the pure decisions the use case and the gate are made of.

type transitionVectors struct {
	Cases []struct {
		Name string `json:"name"`
		Row  *struct {
			State          State     `json:"state"`
			PlatformID     string    `json:"platformId"`
			Revision       int64     `json:"revision"`
			PlatformStatus string    `json:"platformStatus"`
			Onboarded      bool      `json:"onboarded"`
			PurgedAt       time.Time `json:"purgedAt"`
			OffboardingID  string    `json:"offboardingId"`
		} `json:"row"`
		Answer struct {
			PlatformID  string    `json:"platformId"`
			Status      string    `json:"status"`
			Enabled     bool      `json:"enabled"`
			EntitledAt  time.Time `json:"entitledAt"`
			Revision    int64     `json:"revision"`
			Offboarding *struct {
				ID           string    `json:"id"`
				AnnouncedAt  time.Time `json:"announcedAt"`
				OffboardDate time.Time `json:"offboardDate"`
			} `json:"offboarding"`
		} `json:"answer"`
		Found  bool `json:"found"`
		Adopt  bool `json:"adopt"`
		Expect struct {
			Change  bool   `json:"change"`
			To      State  `json:"to"`
			Event   string `json:"event"`
			Start   string `json:"start"`
			Export  bool   `json:"export"`
			Timer   bool   `json:"timer"`
			Cleanup bool   `json:"cleanup"`
			Fresh   bool   `json:"fresh"`
			Failure string `json:"failure"`
			Refused bool   `json:"refused"`
			Stale   bool   `json:"stale"`
		} `json:"expect"`
	} `json:"cases"`
}

func readVectors(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "conformance", "client-lifecycle", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestTransitionVectors(t *testing.T) {
	var v transitionVectors
	readVectors(t, "transitions.json", &v)
	if len(v.Cases) < 30 {
		t.Fatalf("only %d cases", len(v.Cases))
	}
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var row *rowFacts
			if c.Row != nil {
				row = &rowFacts{
					state: c.Row.State, platformID: c.Row.PlatformID, revision: c.Row.Revision, platformStatus: c.Row.PlatformStatus,
					onboarded: c.Row.Onboarded, purgedAt: c.Row.PurgedAt, offboardingID: c.Row.OffboardingID,
				}
			}
			a := PlatformState{
				PlatformID: c.Answer.PlatformID, Status: c.Answer.Status, Enabled: c.Answer.Enabled,
				EntitledAt: c.Answer.EntitledAt, Revision: c.Answer.Revision,
			}
			if o := c.Answer.Offboarding; o != nil {
				a.Offboarding = &PlatformOffboarding{ID: o.ID, AnnouncedAt: o.AnnouncedAt, Date: o.OffboardDate}
			}
			d := decide(row, a, c.Found, c.Adopt)
			e := c.Expect
			got := decision{
				change: e.Change, to: e.To, event: e.Event, start: e.Start, export: e.Export, timer: e.Timer,
				cleanup: e.Cleanup, fresh: e.Fresh, failure: e.Failure, refused: e.Refused, stale: e.Stale,
			}
			if d != got {
				t.Fatalf("decision %+v, want %+v", d, got)
			}
		})
	}
}

func TestGateVectors(t *testing.T) {
	var v struct {
		Cases []struct {
			Name       string `json:"name"`
			State      State  `json:"state"`
			OpenToHeld bool   `json:"openToHeld"`
			Operator   bool   `json:"operator"`
			Expect     struct {
				HTTP struct {
					Status            int    `json:"status"`
					Code              string `json:"code"`
					RetryAfterSeconds int    `json:"retryAfterSeconds"`
				} `json:"http"`
				Dispatch struct {
					Outcome      string `json:"outcome"`
					DelaySeconds int    `json:"delaySeconds"`
				} `json:"dispatch"`
			} `json:"expect"`
		} `json:"cases"`
	}
	readVectors(t, "gate.json", &v)
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			e := httpVerdict(c.State, c.Operator, c.OpenToHeld)
			status, code, retry := 0, "", 0
			if e != nil {
				status, code, retry = e.Status(), e.Code(), int(e.RetryAfter()/time.Second)
			}
			want := c.Expect.HTTP
			if status != want.Status || code != want.Code || retry != want.RetryAfterSeconds {
				t.Fatalf("http %d %s %d, want %+v", status, code, retry, want)
			}
			a, _ := dispatchVerdict(c.State, 15*time.Minute)
			outcome, delay := "", 0
			switch a := a.(type) {
			case Admit:
				outcome = "run"
			case Hold:
				outcome, delay = "defer", int(a.Delay/time.Second)
			case Drop:
				outcome = "ack"
			}
			if outcome != c.Expect.Dispatch.Outcome || delay != c.Expect.Dispatch.DelaySeconds {
				t.Fatalf("dispatch %s %d, want %+v", outcome, delay, c.Expect.Dispatch)
			}
		})
	}
}
