package fwcli

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheGeneratedServicePassesItsOwnCheck generates the service with each answer set and runs its
// own make check (contract section 11). It runs only when FW_TEMPLATE_CHECK says how to resolve the
// framework, because it builds the lint tools, needs sqlc on PATH and takes minutes:
//
//   - worktree (make -C go template-check): a generated go.work points the service at this
//     checkout's four modules, so a framework change that breaks a new service fails here;
//   - release (make -C go template-release-check): GOWORK=off, the released versions go.mod names,
//     from the module proxy, with the go.sum the template carries; what go run .../fw@vX.Y.Z new
//     writes is what this tested.
func TestTheGeneratedServicePassesItsOwnCheck(t *testing.T) {
	mode := os.Getenv("FW_TEMPLATE_CHECK")
	if mode != "worktree" && mode != "release" {
		t.Skip("set FW_TEMPLATE_CHECK=worktree or release (make -C go template-check) to generate and check the service")
	}
	goRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []Answers{plain, twoWords} {
		t.Run(a.Aggregate, func(t *testing.T) {
			// The real path: on macOS the temporary directory is under a symbolic link, and with
			// go.work the go command matches the working directory against the workspace's path.
			tmp, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(tmp, "svc")
			if err := Generate(dir, a); err != nil {
				t.Fatal(err)
			}
			env := append(os.Environ(), "GOFLAGS=")
			switch mode {
			case "worktree":
				work := "go " + goDirective(t, filepath.Join(goRoot, "go.mod")) + "\n\nuse (\n\t.\n"
				for _, m := range []string{"", "ui", "ui/fwui", "flowcatalyst"} {
					work += "\t" + filepath.Join(goRoot, m) + "\n"
				}
				work += ")\n"
				if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte(work), 0o644); err != nil {
					t.Fatal(err)
				}
				env = append(env, "GOWORK="+filepath.Join(dir, "go.work"))
			case "release":
				env = append(env, "GOWORK=off")
			}
			cmd := exec.CommandContext(t.Context(), "make", "check")
			cmd.Dir, cmd.Env = dir, env
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("make check in the service generated for %s failed: %v\n%s", a.Aggregate, err, out)
			}
			t.Logf("make check passed for %s (%s)", a.Aggregate, mode)
		})
	}
}

// goDirective is the go line of a go.mod.
func goDirective(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "go "); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatalf("%s has no go line", path)
	return ""
}
