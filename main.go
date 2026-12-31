// Locgo — Go playground running the Yaegi interpreter, compiled to js/wasm.
package main

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"syscall/js"
	"time"

	"github.com/traefik/yaegi/interp"
	"github.com/traefik/yaegi/stdlib"
)

const evalTimeout = 10 * time.Second

// runner pairs an interpreter with its own output buffer.
type runner struct {
	i   *interp.Interpreter
	buf *bytes.Buffer
}

func newRunner() *runner {
	var b bytes.Buffer
	i := interp.New(interp.Options{Stdout: &b, Stderr: &b})
	if err := i.Use(stdlib.Symbols); err != nil {
		fmt.Println("yaegi stdlib error:", err)
	}
	return &runner{i: i, buf: &b}
}

var (
	repl         *runner // persistent REPL interpreter (snippets)
	importedPkgs = map[string]bool{"fmt": true}
)

func initREPL() {
	repl = newRunner()
	// Pre-import fmt so bare fmt.Println works in snippets.
	if _, err := repl.i.Eval(`import "fmt"`); err != nil {
		fmt.Println("fmt pre-import error:", err)
	}
}

// stripComments removes // and /* */ comments from src.
func stripComments(src string) string {
	var out strings.Builder
	inLine, inBlock := false, false
	runes := []rune(src)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if inLine {
			if c == '\n' {
				inLine = false
				out.WriteRune(c)
			}
			continue
		}
		if inBlock {
			if c == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				inBlock = false
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(runes) {
			if runes[i+1] == '/' {
				inLine = true
				i++
				continue
			}
			if runes[i+1] == '*' {
				inBlock = true
				i++
				continue
			}
		}
		out.WriteRune(c)
	}
	return out.String()
}

// firstKeyword returns the first Go keyword at the start of meaningful
// code in src, or "" if src starts with something else (identifier etc).
func firstKeyword(src string) string {
	src = stripComments(src)
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		fields := strings.FieldsFunc(t, func(r rune) bool {
			return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		})
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "package", "import", "const", "var", "type", "func":
			return fields[0]
		}
		return ""
	}
	return ""
}

// isFullProgram reports whether the code is a complete package program
// rather than a REPL snippet.
func isFullProgram(code string) bool {
	return firstKeyword(code) == "package"
}

// extractImports splits leading import declarations off the code.
func extractImports(code string) (imports string, rest string) {
	lines := strings.Split(code, "\n")
	i := 0
	var imp []string
	inBlock := false
	for ; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if inBlock {
			imp = append(imp, lines[i])
			if strings.HasPrefix(t, ")") {
				inBlock = false
			}
			continue
		}
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		if t == "import" || strings.HasPrefix(t, "import ") {
			if strings.HasSuffix(t, "(") {
				inBlock = true
			}
			imp = append(imp, lines[i])
			continue
		}
		break
	}
	if len(imp) == 0 {
		return "", code
	}
	return strings.Join(imp, "\n"), strings.Join(lines[i:], "\n")
}

var quotedRe = regexp.MustCompile(`"([^"]+)"`)

var posLine1 = regexp.MustCompile(`(?:^|\n)1:(\d+):`)

// fixErrorPositions adjusts yaegi's line-1 error columns, which are offset
// by the wrapper yaegi inserts around REPL snippets:
//   - bare statements -> "package main; func main() {" (27 chars prepended)
//   - declarations    -> "package main;" (13 chars prepended)
//   - full programs   -> no wrapper
func fixErrorPositions(msg string, code string) string {
	off := 0
	switch firstKeyword(code) {
	case "const", "var", "type", "func", "import":
		off = 13
	default:
		off = 27
	}
	return posLine1.ReplaceAllStringFunc(msg, func(m string) string {
		idx := strings.Index(m, "1:")
		col, err := strconv.Atoi(m[idx+2 : len(m)-1])
		if err != nil || col <= off {
			return m
		}
		return m[:idx] + fmt.Sprintf("1:%d:", col-off)
	})
}

// runCode executes code on the given runner. Returns captured program
// output and a non-nil error if evaluation failed or timed out.
func runCode(r *runner, code string) (string, error) {
	r.buf.Reset()
	ctx, cancel := context.WithTimeout(context.Background(), evalTimeout)
	defer cancel()

	done := make(chan struct{})
	var evalErr error
	go func() {
		defer close(done)
		_, err := r.i.EvalWithContext(ctx, code)
		evalErr = err
	}()
	<-done
	if ctx.Err() == context.DeadlineExceeded {
		return r.buf.String(), fmt.Errorf("execution timed out after %v", evalTimeout)
	}
	return r.buf.String(), evalErr
}

// evalSnippet runs one snippet on the REPL interpreter, handling
// import declarations and pre-imported packages.
func evalSnippet(code string) (string, bool) {
	imports, rest := extractImports(code)
	var parts []string
	ok := true

	if strings.TrimSpace(imports) != "" {
		for _, pkg := range quotedRe.FindAllStringSubmatch(imports, -1) {
			path := pkg[1]
			if importedPkgs[path] {
				continue
			}
			out, err := runCode(repl, fmt.Sprintf("import %q", path))
			if err != nil || out != "" {
				parts = append(parts, fmt.Sprintf("import %q: %v", path, firstErr(out, err)))
				ok = false
				continue
			}
			importedPkgs[path] = true
		}
	}

	if strings.TrimSpace(rest) != "" {
		out, err := runCode(repl, rest)
		if out != "" {
			parts = append(parts, strings.TrimRight(out, "\n"))
		}
		if err != nil {
			parts = append(parts, fixErrorPositions(err.Error(), rest))
			ok = false
		}
	}
	return strings.Join(parts, "\n"), ok
}

func firstErr(out string, err error) string {
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(out)
}

// eval is the JS entry point: locgoEval({code}) -> {success, output}
func eval(this js.Value, args []js.Value) interface{} {
	code := ""
	if len(args) > 0 {
		code = args[0].Get("code").String()
	}
	if strings.TrimSpace(code) == "" {
		return map[string]interface{}{"success": true, "output": ""}
	}

	if isFullProgram(code) {
		// Full program: fresh interpreter each run (playground semantics),
		// so re-runs are idempotent and can't collide with REPL state.
		r := newRunner()
		out, err := runCode(r, code)
		if err != nil {
			return map[string]interface{}{"success": false, "output": err.Error()}
		}
		return map[string]interface{}{"success": true, "output": out}
	}

	out, ok := evalSnippet(code)
	return map[string]interface{}{"success": ok, "output": out}
}

// reset is the JS entry point: locgoReset({}) — clears all REPL state.
func reset(this js.Value, args []js.Value) interface{} {
	initREPL()
	importedPkgs = map[string]bool{"fmt": true}
	return map[string]interface{}{"success": true, "output": ""}
}

func main() {
	initREPL()
	js.Global().Set("locgoVersion", "v3")
	js.Global().Set("locgoEval", js.FuncOf(eval))
	js.Global().Set("locgoReset", js.FuncOf(reset))
	<-make(chan struct{})
}