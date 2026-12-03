package database

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestAStatementIsNamedByItsGeneratedNameOrItsFirstKeyword(t *testing.T) {
	t.Parallel()
	for sql, want := range map[string]string{
		"-- name: GetOrder :one\nSELECT id FROM orders WHERE id = $1": "GetOrder",
		"\n  -- name: list_open_orders :many\nSELECT 1":               "list_open_orders",
		"-- name: Bad-Name :one\nSELECT 1":                            "OTHER",
		"-- name: \nSELECT 1":                                         "OTHER",
		"select id from orders":                                       "SELECT",
		"  INSERT INTO orders (id) VALUES ($1)":                       "INSERT",
		"begin":                                                       "BEGIN",
		"commit":                                                      "COMMIT",
		"WITH x AS (SELECT 1) SELECT * FROM x":                        "WITH",
		"-- a comment first\nSELECT 1":                                "OTHER",
		"frobnicate the table":                                        "OTHER",
		"":                                                            "OTHER",
	} {
		if got := queryName(sql); got != want {
			t.Errorf("queryName(%q) = %q, want %q", sql, got, want)
		}
	}
}

func TestOnlyAnUnexpectedErrorIsAFailedStatement(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err    error
		failed bool
		state  string
	}{
		"no error":                {nil, false, ""},
		"a cancelled caller":      {fmt.Errorf("query: %w", context.Canceled), false, ""},
		"a serialization failure": {&pgconn.PgError{Code: "40001"}, false, "40001"},
		"a deadlock":              {&pgconn.PgError{Code: "40P01"}, false, "40P01"},
		"a unique violation":      {fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505"}), false, "23505"},
		"an unknown column":       {&pgconn.PgError{Code: "42703"}, true, "42703"},
		"a bad value":             {&pgconn.PgError{Code: "22P02"}, true, "22P02"},
		"a lost connection":       {errors.New("unexpected EOF"), true, ""},
		"a deadline that ran out": {context.DeadlineExceeded, true, ""},
	} {
		if failed, state := failure(c.err); failed != c.failed || state != c.state {
			t.Errorf("%s: failed %v, SQLSTATE %q", name, failed, state)
		}
	}
}
