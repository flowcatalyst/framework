package fwcli

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// TestTheGeneratedJavaServicePassesMavenVerify generates Java services with each answer set and
// runs ./mvnw -B verify (Java 25, Error Prone, NullAway, all five framework-errorprone checkers,
// embedded PostgreSQL JUnit tests, OpenAPI drift check, and framework-sql-maven-plugin:check).
// In worktree mode it swaps the parent version from 0.6.0 to 0.1.0-SNAPSHOT (installed locally via
// ./mvnw -q install -DskipTests).
func TestTheGeneratedJavaServicePassesMavenVerify(t *testing.T) {
	mode := os.Getenv("FW_TEMPLATE_CHECK")
	if mode != "worktree" && mode != "release" {
		t.Skip("set FW_TEMPLATE_CHECK=worktree or release to generate and verify the Java service")
	}
	idCardsJava := Answers{
		Lang: LangJava, Group: "com.acme.cards", App: "id-cards", Title: "ID Cards",
		Aggregate: "id-card", Plural: "id-cards", Subdomain: "cards", Port: 9000,
	}
	for _, a := range []Answers{plainJava, twoWordsJava, idCardsJava} {
		t.Run(a.Aggregate, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "svc")
			if err := Generate(dir, a); err != nil {
				t.Fatal(err)
			}
			if mode == "worktree" {
				pomPath := filepath.Join(dir, "pom.xml")
				raw, err := os.ReadFile(pomPath)
				if err != nil {
					t.Fatal(err)
				}
				updated := strings.Replace(string(raw), "<version>0.6.0</version>", "<version>0.1.0-SNAPSHOT</version>", 1)
				if err := os.WriteFile(pomPath, []byte(updated), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), "./mvnw", "-B", "verify")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("./mvnw -B verify failed for %s: %v\n%s", a.Aggregate, err, out)
			}
			t.Logf("./mvnw -B verify passed for %s (%s)", a.Aggregate, mode)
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

var rustGitDep = regexp.MustCompile(`(fw-[a-z-]+)\s*=\s*\{\s*git\s*=\s*"https://github\.com/flowcatalyst/framework"(.*?)\s*\}`)

// TestRustTemplateCheck generates Rust services with each answer set, points fw-* dependencies at
// this checkout's rust/crates/ in worktree mode, and verifies formatting, clippy (-D warnings),
// tests (including OpenAPI drift), and CLAUDE.md parity.
func TestRustTemplateCheck(t *testing.T) {
	mode := os.Getenv("FW_TEMPLATE_CHECK")
	if mode != "worktree" && mode != "release" {
		t.Skip("set FW_TEMPLATE_CHECK=worktree or release to generate and verify the Rust service")
	}
	cratesDir, err := filepath.Abs(filepath.Join("..", "..", "rust", "crates"))
	if err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(t.TempDir(), "cargo-target")
	for _, a := range []Answers{plainRust, twoWordsRust, idCardsRust} {
		t.Run(a.Aggregate, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "svc")
			if err := Generate(dir, a); err != nil {
				t.Fatal(err)
			}
			if mode == "worktree" {
				cargoPath := filepath.Join(dir, "Cargo.toml")
				raw, err := os.ReadFile(cargoPath)
				if err != nil {
					t.Fatal(err)
				}
				updated := rustGitDep.ReplaceAllStringFunc(string(raw), func(match string) string {
					parts := rustGitDep.FindStringSubmatch(match)
					crateName, rest := parts[1], parts[2]
					localPath := filepath.ToSlash(filepath.Join(cratesDir, crateName))
					return crateName + ` = { path = "` + localPath + `"` + rest + ` }`
				})
				if err := os.WriteFile(cargoPath, []byte(updated), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			env := append(os.Environ(), "CARGO_TARGET_DIR="+targetDir)
			for _, args := range [][]string{
				{"cmp", "AGENTS.md", "CLAUDE.md"},
				{"cargo", "fmt", "--all", "--check"},
				{"cargo", "clippy", "--all-targets", "--", "-D", "warnings"},
				{"cargo", "test"},
			} {
				cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
				cmd.Dir, cmd.Env = dir, env
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s failed for %s: %v\n%s", strings.Join(args, " "), a.Aggregate, err, out)
				}
			}
			t.Logf("rust template check passed for %s (%s)", a.Aggregate, mode)
		})
	}
}
