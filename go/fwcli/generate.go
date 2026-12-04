package fwcli

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The template, the pinned lint tools and the skills, embedded. go.mod and go.sum are stored as
// *.tmpl: //go:embed does not reach into a directory that holds another module's go.mod.
//
//go:embed all:_template/go-service
var templateFS embed.FS

//go:embed lint-tools/go.mod.tmpl lint-tools/go.sum.tmpl
var lintFS embed.FS

//go:embed all:skills
var skillsFS embed.FS

const (
	templateRoot = "_template/go-service"
	// aggregateDir is the template's aggregate package, which fw renames.
	aggregateDir = "sampleitem"
	// recordPath is the record of a generation, read by fw skills update.
	recordPath = ".fw/template.json"
)

// Record is .fw/template.json: what made the service.
type Record struct {
	Template string            `json:"template"`
	FW       string            `json:"fw"`
	Modules  map[string]string `json:"modules"`
	Answers  Answers           `json:"answers"`
	Skills   string            `json:"skills"`
}

// file is one generated file: its path in the service and its content.
type file struct {
	path string
	data []byte
	mode fs.FileMode
}

// render returns every file fw new writes for the answers, in path order.
func render(a Answers) ([]file, error) {
	rep := replacer(a)
	var out []file
	err := fs.WalkDir(templateFS, templateRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := templateFS.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, templateRoot+"/")
		switch rel {
		case "go.mod.tmpl":
			rel = "go.mod"
		case "go.sum.tmpl":
			// checksums are not text with tokens in them
			out = append(out, file{"go.sum", data, 0o644})
			return nil
		}
		if rel == "AGENTS.md" {
			out = append(out, file{"CLAUDE.md", []byte(rep.Replace(string(data))), 0o644})
		}
		text := rep.Replace(string(data))
		switch rel {
		case openAPIPath:
			text = sortOpenAPI(text)
		case modelsPath:
			text = sortModels(text)
		}
		if source, ok := strings.CutSuffix(p, "_templ.go"); ok {
			templ, err := templateFS.ReadFile(source + ".templ")
			if err != nil {
				return err
			}
			text = fixTemplColumns(text, string(templ), rep)
		}
		out = append(out, file{rep.Replace(rel), []byte(text), 0o644})
		return nil
	})
	if err != nil {
		return nil, err
	}
	lint, err := lintFiles(a)
	if err != nil {
		return nil, err
	}
	out = append(out, lint...)
	skills, err := skillFiles()
	if err != nil {
		return nil, err
	}
	out = append(out, skills...)
	record, err := json.MarshalIndent(Record{
		Template: "go-service", FW: Version(), Modules: moduleSet(), Answers: a, Skills: Version(),
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, file{recordPath, append(record, '\n'), 0o644})
	slices.SortFunc(out, func(x, y file) int { return strings.Compare(x.path, y.path) })
	return out, nil
}

// lintFiles are tools/lint/go.mod and go.sum: the framework's pinned lint tools (go/tools), under
// the service's module path.
func lintFiles(a Answers) ([]file, error) {
	mod, err := lintFS.ReadFile("lint-tools/go.mod.tmpl")
	if err != nil {
		return nil, err
	}
	sum, err := lintFS.ReadFile("lint-tools/go.sum.tmpl")
	if err != nil {
		return nil, err
	}
	first, rest, ok := strings.Cut(string(mod), "\n")
	if !ok || !strings.HasPrefix(first, "module ") {
		return nil, errors.New("fw: the embedded lint tools' go.mod does not start with its module line")
	}
	return []file{
		{"tools/lint/go.mod", []byte("module " + a.Module + "/tools/lint\n" + rest), 0o644},
		{"tools/lint/go.sum", sum, 0o644},
	}, nil
}

// skillFiles are every embedded skill, in both places agents look.
func skillFiles() ([]file, error) {
	var out []file
	err := fs.WalkDir(skillsFS, "skills", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := skillsFS.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "skills/")
		out = append(out, file{".agents/skills/" + rel, data, 0o644}, file{".claude/skills/" + rel, data, 0o644})
		return nil
	})
	return out, err
}

// skillNames are the embedded skills' folders.
func skillNames() ([]string, error) {
	entries, err := skillsFS.ReadDir("skills")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// templateNames are the top-level names the template's aggregate package declares that are not
// made from the aggregate's tokens: the aggregate may not be named so that its Go names hit one.
func templateNames() ([]string, error) {
	s := formsOf(sample)
	fset := token.NewFileSet()
	var names []string
	dir := templateRoot + "/" + aggregateDir
	entries, err := templateFS.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := templateFS.ReadFile(dir + "/" + e.Name())
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(fset, e.Name(), src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, n := range declaredNames(f) {
			if !strings.Contains(n, s.aggPascal) && !strings.Contains(n, s.aggCamel) {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func declaredNames(f *ast.File) []string {
	var out []string
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				out = append(out, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					out = append(out, s.Name.Name)
				case *ast.ValueSpec:
					for _, n := range s.Names {
						out = append(out, n.Name)
					}
				}
			}
		}
	}
	return out
}

// Generate writes the service into dir, which must not exist or be empty. It writes nothing when
// the answers are refused.
func Generate(dir string, a Answers) error {
	names, err := templateNames()
	if err != nil {
		return err
	}
	if err := a.Check(names); err != nil {
		return err
	}
	if err := emptyOrMissing(dir); err != nil {
		return err
	}
	files, err := render(a)
	if err != nil {
		return err
	}
	for _, f := range files {
		target := filepath.Join(dir, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // a repository's folders, read by everyone who clones it
			return err
		}
		if err := os.WriteFile(target, f.data, f.mode); err != nil {
			return err
		}
	}
	return nil
}

func emptyOrMissing(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case len(entries) > 0:
		return fmt.Errorf("%s is not empty: fw new writes only into a new or empty directory", dir)
	}
	return nil
}

// moduleSet is the framework modules the template requires, read from its go.mod: the set the
// template was tested with.
func moduleSet() map[string]string {
	mod, err := templateFS.ReadFile(path.Join(templateRoot, "go.mod.tmpl"))
	if err != nil {
		panic("fw: the embedded template has no go.mod: " + err.Error())
	}
	set := map[string]string{}
	for line := range strings.SplitSeq(string(mod), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.HasPrefix(fields[0], frameworkModule) {
			set[fields[0]] = fields[1]
		}
	}
	return set
}

// frameworkModule is the core module's path, the prefix of the other three.
const frameworkModule = "github.com/flowcatalyst/framework/go"
