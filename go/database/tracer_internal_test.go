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

func TestScrubSQLReplacesLiteralsAndPreservesPlaceholdersAndComments(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, want string
	}{
		{
			"-- name: GetOrder :one\nSELECT id, col1 FROM orders WHERE client_id = $1 AND id = $2",
			"-- name: GetOrder :one\nSELECT id, col1 FROM orders WHERE client_id = $1 AND id = $2",
		},
		{
			"SELECT * FROM users WHERE email = 'ada@example.com' AND status = 'it''s' AND age > 42 AND score = 3.14e-2",
			"SELECT * FROM users WHERE email = ? AND status = ? AND age > ? AND score = ?",
		},
		{
			`SELECT "col_1" FROM t WHERE body = $$secret 'text'$$ AND tag = $q$hello$q$ AND raw = E'a\'b' AND bits = B'1010' AND hex = 0xdead`,
			`SELECT "col_1" FROM t WHERE body = ? AND tag = ? AND raw = ? AND bits = ? AND hex = ?`,
		},
		{
			"SELECT $1::text, $2::int LIMIT 100 OFFSET 0",
			"SELECT $1::text, $2::int LIMIT ? OFFSET ?",
		},
	}
	for _, tc := range cases {
		if got := scrubSQL(tc.in); got != tc.want {
			t.Errorf("scrubSQL(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
		}
	}
}
