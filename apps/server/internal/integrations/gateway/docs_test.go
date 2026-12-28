package gateway

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// reference is what people who write an integration read. A change to the API changes it too. It is a link to
// docs/integrations.md: go test reruns for a changed file only when it opens it by a path inside the module.
const reference = "testdata/integrations.md"

// statusCodes are the error statuses the gateway may name; one that is missing here fails the test.
var statusCodes = map[string]int{
	"StatusBadRequest": http.StatusBadRequest, "StatusUnauthorized": http.StatusUnauthorized,
	"StatusForbidden": http.StatusForbidden, "StatusNotFound": http.StatusNotFound,
	"StatusMethodNotAllowed": http.StatusMethodNotAllowed, "StatusConflict": http.StatusConflict,
	"StatusGone": http.StatusGone, "StatusRequestEntityTooLarge": http.StatusRequestEntityTooLarge,
	"StatusUnprocessableEntity": http.StatusUnprocessableEntity, "StatusTooManyRequests": http.StatusTooManyRequests,
	"StatusInternalServerError": http.StatusInternalServerError, "StatusBadGateway": http.StatusBadGateway,
	"StatusServiceUnavailable": http.StatusServiceUnavailable,
}

func sourceFiles(t *testing.T, dir string) []*ast.File {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []*ast.File
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

// constants are the values of the string constants of package integrations that keep accepts.
func constants(t *testing.T, keep func(name, typ string) bool) []string {
	t.Helper()
	var out []string
	for _, f := range sourceFiles(t, "..") {
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			typ, _ := spec.Type.(*ast.Ident)
			for i, value := range spec.Values {
				lit, ok := value.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING || !keep(spec.Names[i].Name, fmt.Sprint(typ)) {
					continue
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, s)
			}
			return true
		})
	}
	return out
}

func errorStatuses(t *testing.T) []int {
	t.Helper()
	var out []int
	for _, f := range sourceFiles(t, ".") {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || fmt.Sprint(sel.X) != "http" || !strings.HasPrefix(sel.Sel.Name, "Status") || sel.Sel.Name == "StatusText" {
				return true
			}
			switch sel.Sel.Name {
			case "StatusOK", "StatusCreated", "StatusAccepted", "StatusNoContent":
			default:
				code, known := statusCodes[sel.Sel.Name]
				if !known {
					t.Errorf("add http.%s to statusCodes", sel.Sel.Name)
				}
				out = append(out, code)
			}
			return true
		})
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestTheReferenceIsComplete(t *testing.T) {
	raw, err := os.ReadFile(reference)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)

	served := map[string]bool{}
	for _, r := range routes {
		call := r.method + " " + strings.ReplaceAll(r.path, "*", "{id}")
		served[call] = true
		if !strings.Contains(doc, "`"+call+"`") {
			t.Errorf("the route `%s` is not in the reference", call)
		}
	}
	for _, m := range regexp.MustCompile("`((?:GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS) /[^`]*)`").FindAllStringSubmatch(doc, -1) {
		if !served[m[1]] {
			t.Errorf("the reference names `%s`, which is not a route", m[1])
		}
	}

	of := func(want string) func(string, string) bool {
		return func(_, typ string) bool { return typ == want }
	}
	var reasons []string
	for reason := range refusals {
		reasons = append(reasons, string(reason))
	}
	for what, names := range map[string][]string{
		"capability":          constants(t, of("Capability")),
		"refusal reason":      reasons,
		"event type":          constants(t, func(name, _ string) bool { return strings.HasPrefix(name, "type") }),
		"message status":      constants(t, of("SendState")),
		"confirmation status": constants(t, of("ConfirmationState")),
	} {
		if len(names) == 0 {
			t.Errorf("found no %s in the code", what)
		}
		for _, name := range names {
			if !strings.Contains(doc, "`"+name+"`") {
				t.Errorf("the %s `%s` is not in the reference", what, name)
			}
		}
	}

	statuses := errorStatuses(t)
	if len(statuses) == 0 {
		t.Error("found no error status in the code")
	}
	for _, status := range statuses {
		if !regexp.MustCompile(fmt.Sprintf(`(?m)^\|\s*%d\s*\|`, status)).MatchString(doc) {
			t.Errorf("the error status %d has no row in the reference", status)
		}
	}
}
