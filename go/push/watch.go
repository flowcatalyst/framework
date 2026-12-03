package push

import (
	"context"
	"errors"
	"fmt"

	"github.com/flowcatalyst/framework/go/fw"
)

// Watch subscribes in-process to the given concrete topics for cx's client, enforcing the same
// client isolation, stream limits, principal revocation, and shutdown drain as /push/stream.
// onEntry is called in delivery order for each matching push until ctx is cancelled, the stream is
// revoked/drained, or onEntry returns a non-nil error.
//
// Intended for server-side bridges such as fwui.Live (push -> Datastar SSE). Returns
// [ErrPlatformDriver] when push.driver=platform.
func (p *Pushes) Watch(ctx context.Context, cx fw.Context, topics []string, onEntry func(Entry) error) error {
	if p == nil || p.hub == nil {
		return ErrPlatformDriver
	}
	if len(topics) == 0 {
		return errors.New("push: Watch requires at least one topic")
	}
	if len(topics) > p.cfg.maxTopics {
		return fmt.Errorf("push: Watch accepts at most %d topics", p.cfg.maxTopics)
	}
	cleaned := make([]string, 0, len(topics))
	seen := make(map[string]struct{}, len(topics))
	for _, t := range topics {
		if err := CheckTopic(t); err != nil {
			return err
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		cleaned = append(cleaned, t)
	}

	var principal string
	if pr, ok := cx.Principal(); ok {
		principal = pr.String()
	}
	client := cx.Client().String()
	platform := cx.Client() == fw.PlatformClient
	sub := subscription{
		topics:    cleaned,
		client:    client,
		principal: principal,
	}
	s, _, err := p.hub.open(sub, platform, 0, false)
	if err != nil {
		return err
	}
	defer p.hub.close(s, endClient)

	for {
		for {
			f := s.next()
			if f == nil {
				break
			}
			if err := onEntry(f.Entry); err != nil {
				return err
			}
			p.metrics.delivered.Inc()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.done:
			return nil
		case <-s.ready:
		}
	}
}
