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
