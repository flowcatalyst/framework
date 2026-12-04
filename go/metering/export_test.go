package metering

import (
	"context"

	"github.com/flowcatalyst/framework/go/database"
)

// LogPass runs one pass of the log driver, for the tests.
func (m *Meters) LogPass(ctx context.Context, db *database.DB) error { return m.logPass(ctx, db) }
