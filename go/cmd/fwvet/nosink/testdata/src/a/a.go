package a

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/flowcatalyst/framework/go/config"
	"github.com/flowcatalyst/framework/go/httpfw"
	"github.com/flowcatalyst/framework/go/objectstore"
	"github.com/flowcatalyst/framework/go/protect"
	"github.com/flowcatalyst/framework/go/trace"
	"github.com/flowcatalyst/framework/go/usecase"
)

func badDirect(ctx context.Context, log *slog.Logger, sec config.Secret, pii protect.Value, signed objectstore.SignedURL) error {
	log.InfoContext(ctx, "secret", "val", sec.Reveal())                 // want `sensitive value \(config\.Secret\.Reveal\) must not be passed to slog\.InfoContext`
	log.WarnContext(ctx, "pii", slog.String("ssn", pii.Reveal()))       // want `sensitive value \(protect\.Value\.Reveal\) must not be passed to slog\.String`
	trace.SpanFromContext(ctx).SetAttr(trace.String("url", signed.URL)) // want `sensitive value \(objectstore\.SignedURL\.URL\) must not be passed to trace\.String`
	_ = fmt.Errorf("bad token %s", sec.Reveal())                              // want `sensitive value \(config\.Secret\.Reveal\) must not be passed to fmt\.Errorf`
	_ = usecase.Validation(usecase.MustErrorCode("BAD"), pii.Reveal())        // want `sensitive value \(protect\.Value\.Reveal\) must not be passed to usecase\.Validation`
	_ = httpfw.Validation(signed.URL)                                         // want `sensitive value \(objectstore\.SignedURL\.URL\) must not be passed to httpfw\.Validation`
	return errors.New(sec.Reveal())                                           // want `sensitive value \(config\.Secret\.Reveal\) must not be passed to errors\.New`
}

func badViaLocal(ctx context.Context, log *slog.Logger, sec config.Secret, signed objectstore.SignedURL) error {
	raw := sec.Reveal()
	copied := "Bearer " + raw
	log.ErrorContext(ctx, "failed", "hdr", copied) // want `sensitive value \(config\.Secret\.Reveal\) must not be passed to slog\.ErrorContext`
	u := signed.URL
	return fmt.Errorf("redirect to %s", u) // want `sensitive value \(objectstore\.SignedURL\.URL\) must not be passed to fmt\.Errorf`
}

func sendWithAuth(header string) int { return len(header) }

func good(ctx context.Context, log *slog.Logger, sec config.Secret, pii protect.Value, signed objectstore.SignedURL) string {
	log.InfoContext(ctx, "redacted", "sec", sec, "pii", pii, "signed", signed)
	_ = fmt.Sprintf("Bearer %s", sec.Reveal())
	status := sendWithAuth("Bearer " + sec.Reveal())
	_ = fmt.Errorf("upstream answered %d", status)
	return pii.Reveal()
}
