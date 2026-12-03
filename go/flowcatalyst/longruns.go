package flowcatalyst

import (
	"context"

	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/longrun"
)

// ServeLongRuns is the receiving half of long-running operations (long-running operations contract,
// section 6.1). It tells runs where the platform delivers the runs' dispatch jobs,
// {flowcatalyst.subscription-target-base-url}{flowcatalyst.receivers.path}/dispatch/long-runs, with
// the application's code on the platform as the first segment of every job's code, and registers
// the one handler of the named dispatch endpoint "long-runs" for the pattern
// {application}:long-run:*. The handler gives each delivery to [longrun.Runs.Deliver] with the
// delivery's Context (the application's service principal, acting for the run's client) and
// answers what it decides: [Ack], or [Defer] when another delivery holds the run. An error is a
// 503 and the platform delivers the job again.
//
// Call it in the build function, after [Build] and longrun's Build and before [Platform.Routes].
// With flowcatalyst.enabled true it needs flowcatalyst.subscription-target-base-url and the
// receivers (a *fw.StartupError otherwise). With the module disabled nothing delivers a dispatch
// job, so it registers nothing, logs a warning, and a run cannot be started (longrun.Start fails).
func ServeLongRuns(p *Platform, runs *longrun.Runs) error {
	if !p.client.Enabled() {
		p.log.WarnContext(p.ctx, "flowcatalyst: the module is disabled, so nothing delivers the dispatch jobs of long-running operations; a run cannot be started")
		return nil
	}
	var problems []fw.Problem
	if p.targetBase == "" {
		problems = append(problems, fw.Problem{
			Module: ModuleID, Key: p.s.targetBaseURL.Setting().Key(),
			Message: "required to run long-running operations: the platform delivers their dispatch jobs to this service's own receiver",
		})
	}
	if !p.s.rEnabled.Get(p.b) {
		problems = append(problems, fw.Problem{
			Module: ModuleID, Key: p.s.rEnabled.Setting().Key(),
			Message: "must be true to run long-running operations: their dispatch jobs are delivered to the receivers",
		})
	}
	if len(problems) > 0 {
		return &fw.StartupError{Problems: problems}
	}
	app := p.client.app.String()
	target := p.resolveTarget(p.s.rPath.Get(p.b) + "/dispatch/" + longrun.EndpointName)
	if err := runs.DeliverTo(app, target); err != nil {
		return &fw.StartupError{Problems: []fw.Problem{{Module: ModuleID, Key: p.s.targetBaseURL.Setting().Key(), Message: err.Error()}}}
	}
	return OnDispatchNamed(p.recv, longrun.EndpointName, longrun.JobCodePattern(app),
		func(ctx context.Context, cx fw.Context, d Delivery[longrun.Delivery]) (DispatchResult, error) {
			out, err := runs.Deliver(ctx, cx, d.Data)
			if err != nil {
				return nil, err
			}
			if out.RetryIn > 0 {
				return Defer{Delay: out.RetryIn}, nil
			}
			return Ack{}, nil
		})
}
