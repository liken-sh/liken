package simulate_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// mutant is the real code with patches in it. The program that buildMutants
// builds contains every mutant, and runs as one of them when the variable
// mutantVariable has its number, which counts from 1.
type mutant []patch

const mutantVariable = "SIMULATE_MUTANT"

// mutantSwitch is a file that only the overlay adds to each package.
const mutantSwitch = `package %s

import (
	"os"
	"strconv"
)

var mutantNumber, _ = strconv.Atoi(os.Getenv("` + mutantVariable + `"))
`

// buildMutants builds one simulator with every mutant, and returns the overlay of its build too. A build for each one
// compiles two packages and links a program each time.
//
// A function that a patch changes keeps its code, and gets a copy with the
// patch. The function starts with a call of the copy when the program runs as
// that mutant. All of this is in the overlay of the build, so the real code
// has no branch for a bug.
func buildMutants(t *testing.T, mutants []mutant) (program, overlay string) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]*mutatedFile{}
	for i, m := range mutants {
		texts := map[string]string{}
		for _, p := range m {
			if files[p.file] == nil {
				files[p.file] = readFile(t, filepath.Join("..", p.file))
			}
			if _, ok := texts[p.file]; !ok {
				texts[p.file] = files[p.file].text
			}
			if n := strings.Count(texts[p.file], p.old); n != 1 {
				t.Fatalf("the text to replace occurs %d times in %s, want 1: %q", n, p.file, p.old)
			}
			texts[p.file] = strings.Replace(texts[p.file], p.old, p.new, 1)
		}
		for name, text := range texts {
			files[name].add(t, i+1, text)
		}
	}
	replace := map[string]string{}
	place := func(real string, content []byte) {
		path, err := filepath.Abs(real)
		if err != nil {
			t.Fatal(err)
		}
		replace[path] = filepath.Join(dir, strconv.Itoa(len(replace))+".go")
		write(t, replace[path], content)
	}
	for name, f := range files {
		place(filepath.Join("..", name), f.source(t))
	}
	place("../mutant_number.go", fmt.Appendf(nil, mutantSwitch, "replica"))
	place("mutant_number.go", fmt.Appendf(nil, mutantSwitch, "simulate"))
	list, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		t.Fatal(err)
	}
	overlay = filepath.Join(dir, "overlay.json")
	write(t, overlay, list)
	program = filepath.Join(dir, "simulator")
	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags=-s -w", "-overlay", overlay, "-o", program, "./search")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the simulator with the mutants: %v\n%s", err, out)
	}
	return program, overlay
}

// mutatedFile is a file of the real code and the copies of its functions.
type mutatedFile struct {
	path, text string
	functions  map[string]*ast.FuncDecl
	fset       *token.FileSet
	calls      map[string]string // at the start of each function
	copies     strings.Builder
}

func readFile(t *testing.T, path string) *mutatedFile {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f := &mutatedFile{path: path, text: string(text), calls: map[string]string{}}
	f.fset, f.functions, _ = functionsOf(t, path, f.text)
	return f
}

// functionsOf returns each function by its receiver and name, and the text
// that is in no function.
func functionsOf(t *testing.T, path, text string) (*token.FileSet, map[string]*ast.FuncDecl, string) {
	t.Helper()
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, path, text, 0)
	if err != nil {
		t.Fatal(err)
	}
	functions, rest, end := map[string]*ast.FuncDecl{}, "", 0
	for _, d := range parsed.Decls {
		if f, ok := d.(*ast.FuncDecl); ok {
			name := f.Name.Name
			if f.Recv != nil {
				name = printed(t, f.Recv.List[0].Type) + "." + name
			}
			functions[name] = f
			rest += text[end:fset.Position(f.Pos()).Offset]
			end = fset.Position(f.End()).Offset
		}
	}
	return fset, functions, rest + text[end:]
}

func printed(t *testing.T, node ast.Node) string {
	t.Helper()
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), node); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// add gives each function that differs in the text of the mutant a copy.
func (f *mutatedFile) add(t *testing.T, number int, text string) {
	t.Helper()
	fset, functions, rest := functionsOf(t, f.path, text)
	if _, _, real := functionsOf(t, f.path, f.text); rest != real || len(functions) != len(f.functions) {
		t.Fatalf("mutant %d changes %s outside of a function", number, f.path)
	}
	for name, changed := range functions {
		start, end := fset.Position(changed.Pos()).Offset, fset.Position(changed.End()).Offset
		body, original := text[start:end], f.functions[name]
		if body == f.text[f.fset.Position(original.Pos()).Offset:f.fset.Position(original.End()).Offset] {
			continue
		}
		at := fset.Position(changed.Name.Pos()).Offset - start
		copied := fmt.Sprintf("%sMutant%d", changed.Name.Name, number)
		f.copies.WriteString("\n" + body[:at] + copied + body[at+len(changed.Name.Name):] + "\n")
		f.calls[name] += callOf(t, original, copied, number)
	}
}

// callOf is the statement that calls the copy in place of the function.
func callOf(t *testing.T, f *ast.FuncDecl, copied string, number int) string {
	t.Helper()
	var args []string
	for _, field := range f.Type.Params.List {
		if len(field.Names) == 0 {
			t.Fatalf("%s has a parameter with no name", f.Name.Name)
		}
		for _, name := range field.Names {
			args = append(args, name.Name)
		}
		if _, ok := field.Type.(*ast.Ellipsis); ok {
			args[len(args)-1] += "..."
		}
	}
	call := copied + "(" + strings.Join(args, ", ") + ")"
	if f.Recv != nil {
		call = f.Recv.List[0].Names[0].Name + "." + call
	}
	if f.Type.Results != nil {
		return fmt.Sprintf("if mutantNumber == %d { return %s }; ", number, call)
	}
	return fmt.Sprintf("if mutantNumber == %d { %s; return }; ", number, call)
}

// source is the file with the calls and the copies.
func (f *mutatedFile) source(t *testing.T) []byte {
	t.Helper()
	type insertion struct {
		offset int
		text   string
	}
	var insertions []insertion
	for name, calls := range f.calls {
		insertions = append(insertions, insertion{f.fset.Position(f.functions[name].Body.Lbrace).Offset + 1, calls})
	}
	slices.SortFunc(insertions, func(a, b insertion) int { return b.offset - a.offset })
	text := f.text
	for _, i := range insertions {
		text = text[:i.offset] + " " + i.text + text[i.offset:]
	}
	return []byte(text + f.copies.String())
}
