package pgembed

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// envNonDefault switches on the test that starts a server of every supported version other than
// the default. It downloads each version's binaries once and takes a while, so it is not part of
// the ordinary run: FW_TEST_NON_DEFAULT_POSTGRES=1 go test ./internal/pgembed -run NonDefault.
const envNonDefault = "FW_TEST_NON_DEFAULT_POSTGRES"

func TestParseVersion(t *testing.T) {
	cases := []struct {
		raw     string
		want    Version
		wantErr bool
	}{
		{raw: "", want: V18},
		{raw: "18", want: V18},
		{raw: "17", want: V17},
		{raw: "16", wantErr: true},
		{raw: "19", wantErr: true},
		{raw: "18.3.0", wantErr: true},
		{raw: "latest", wantErr: true},
		{raw: " 17", wantErr: true},
	}
	for _, c := range cases {
		got, err := ParseVersion(c.raw)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseVersion(%q) = %q, want an error", c.raw, got)
				continue
			}
			for _, part := range []string{EnvVersion, "\"" + c.raw + "\"", "17, 18"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("ParseVersion(%q) error %q does not name %s", c.raw, err, part)
				}
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseVersion(%q) = %q, %v; want %q", c.raw, got, err, c.want)
		}
	}
}

func TestEveryVersionHasBinaries(t *testing.T) {
	if len(Versions()) == 0 {
		t.Fatal("no supported versions")
	}
	for _, v := range Versions() {
		if _, ok := v.library(); !ok {
			t.Errorf("version %q has no library version", v)
		}
		if got, err := ParseVersion(string(v)); err != nil || got != v {
			t.Errorf("ParseVersion(%q) = %q, %v", v, got, err)
		}
		if v.Major() == 0 || string(v) != strings.TrimSpace(string(v)) {
			t.Errorf("version %q has no major number", v)
		}
	}
	if _, ok := Version("16").library(); ok {
		t.Error("an unsupported version has a library version")
	}
}

func TestConfiguredVersionReadsTheEnvironment(t *testing.T) {
	t.Setenv(EnvVersion, "")
	if v, err := ConfiguredVersion(); err != nil || v != DefaultVersion {
		t.Errorf("unset: %q, %v; want the default %q", v, err, DefaultVersion)
	}
	t.Setenv(EnvVersion, "17")
	if v, err := ConfiguredVersion(); err != nil || v != V17 {
		t.Errorf("17: %q, %v", v, err)
	}
}

func TestStartRefusesABadVersionBeforeStartingAnything(t *testing.T) {
	t.Setenv(EnvVersion, "15")
	url, stop, err := Start(context.Background())
	if err == nil {
		stop()
		t.Fatalf("Start with %s=15 returned %q, want an error", EnvVersion, url)
	}
	if !strings.Contains(err.Error(), EnvVersion) || !strings.Contains(err.Error(), "\"15\"") {
		t.Errorf("error %q does not name the variable and the value", err)
	}
}

// TestStartNonDefaultVersions starts a server of each supported version other than the default and
// asks it for its version.
func TestStartNonDefaultVersions(t *testing.T) {
	if os.Getenv(envNonDefault) == "" { //nolint:forbidigo // opt-in switch of this test only
		t.Skipf("%s is not set", envNonDefault)
	}
	for _, v := range Versions() {
		if v == DefaultVersion {
			continue
		}
		t.Run(string(v), func(t *testing.T) {
			ctx := t.Context()
			url, stop, err := StartVersion(ctx, v)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			conn, err := pgx.Connect(ctx, url+"?sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(context.Background())
			var num int
			if err := conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&num); err != nil {
				t.Fatal(err)
			}
			if num/10000 != v.Major() {
				t.Errorf("server_version_num = %d, want major %d", num, v.Major())
			}
		})
	}
}
