package database

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScrubSQLStripsPlantedCanaries(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "conformance", "trace", "canaries.json"))
	if err != nil {
		t.Fatalf("read canaries.json: %v", err)
	}
	var cf struct {
		Canaries map[string]string `json:"canaries"`
	}
	if err := json.Unmarshal(raw, &cf); err != nil {
		t.Fatalf("parse canaries.json: %v", err)
	}

	sql := fmt.Sprintf(
		"-- name: FindCustomer :one\nSELECT id FROM customers WHERE email = '%s' AND note = $tag$%s$tag$ AND seq = %s AND id = $1",
		cf.Canaries["sqlStringLiteral"], cf.Canaries["sqlDollarLiteral"], cf.Canaries["sqlNumberLiteral"],
	)
	scrubbed := scrubSQL(sql)
	if !strings.Contains(scrubbed, "-- name: FindCustomer :one") || !strings.Contains(scrubbed, "$1") {
		t.Fatalf("scrubSQL corrupted header or placeholder: %s", scrubbed)
	}
	for _, key := range []string{"sqlStringLiteral", "sqlDollarLiteral", "sqlNumberLiteral"} {
		if strings.Contains(scrubbed, cf.Canaries[key]) {
			t.Errorf("canary %q leaked into scrubbed SQL: %s", key, scrubbed)
		}
	}
}
