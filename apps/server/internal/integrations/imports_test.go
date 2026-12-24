package integrations

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const internalPath = "github.com/Gabo-div/n8n-assistant/server/internal/"

// imports maps every Go file of the server, by its path from the module's root, to what it imports.
func imports(t *testing.T) map[string][]string {
	t.Helper()
	const root = "../.."
	out := map[string][]string{}
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") {
			return err
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for _, imp := range parsed.Imports {
			imported, _ := strconv.Unquote(imp.Path.Value)
			out[rel] = append(out[rel], imported)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestImports keeps the walls up: what outside programs reach stays apart from the owner's data and the live
// connections, and nothing else builds on it.
func TestImports(t *testing.T) {
	forbidden := []string{"tasks", "memory", "chat", "ingest", "inbox", "agents", "providers", "outputs", "archive",
		"modes", "mcpserver", "syncer", "whatsapp", "telegram"}
	served := false
	for file, paths := range imports(t) {
		dir := path.Dir(file)
		ours := dir == "internal/integrations" || strings.HasPrefix(dir, "internal/integrations/")
		for _, imported := range paths {
			name, local := strings.CutPrefix(imported, internalPath)
			top, _, _ := strings.Cut(name, "/")
			switch {
			case !local:
			case ours:
				if !strings.HasSuffix(file, "_test.go") && slices.Contains(forbidden, top) {
					t.Errorf("%s imports %s", file, imported)
				}
			case top != "integrations":
			case dir == "internal/api" || dir == "internal/app":
				served = true
			default:
				t.Errorf("%s imports %s", file, imported)
			}
		}
	}
	// Without this, a walk that looked in the wrong place would pass.
	if !served {
		t.Error("found no import of integrations in api or app")
	}
}
