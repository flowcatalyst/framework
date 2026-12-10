package clientlifecycle

import (
	"context"

	"github.com/flowcatalyst/framework/go/fw"
)

// Fresh reads a client's row past the cache: the tests' view of the table.
func (r *Registry) Fresh(ctx context.Context, client fw.ClientID) (Client, bool, error) {
	c, _, found, err := readRow(ctx, r.db.Pool(), client, false)
	return c, found, err
}

// Filled reports whether the registry has been filled from the platform at least once.
func (r *Registry) Filled() bool { return r.filled.Load() }
