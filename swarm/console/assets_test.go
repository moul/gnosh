package console

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// scanJS walks JavaScript source with a small tokenizer (strings, template
// literals with nested ${}, regex literals, comments) and reports the first
// unbalanced (), [] or {}. It is a guard against broken hand edits of the
// embedded assets, not a parser.
func scanJS(src string) error {
	type open struct {
		ch   byte
		line int
	}
	var stack []open
	line := 1
	prev := byte('(') // last significant character, to tell a regex from a division
	prevWord := ""
	closing := map[byte]byte{')': '(', ']': '[', '}': '{'}
	i := 0
	// templateDepth holds, for each open template literal, the brace depth at
	// which its ${ started.
	var templates []int
	isIdent := func(c byte) bool {
		return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	var scanTemplate func() error
	scanTemplate = func() error { // i is just after a backtick or a closing } of ${
		for i < len(src) {
			c := src[i]
			switch {
			case c == '\\':
				i += 2
				continue
			case c == '\n':
				line++
			case c == '`':
				i++
				return nil
			case c == '$' && i+1 < len(src) && src[i+1] == '{':
				templates = append(templates, len(stack))
				stack = append(stack, open{'{', line})
				i += 2
				return errTemplateExpr
			}
			i++
		}
		return fmt.Errorf("unterminated template literal")
	}
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
			continue
		case c == ' ' || c == '\t' || c == '\r':
			i++
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return fmt.Errorf("line %d: unterminated comment", line)
			}
			line += strings.Count(src[i:i+2+end+2], "\n")
			i += 2 + end + 2
			continue
		case c == '"' || c == '\'':
			start := line
			i++
			for i < len(src) && src[i] != c {
				if src[i] == '\\' {
					i++
				} else if src[i] == '\n' {
					return fmt.Errorf("line %d: newline in string", start)
				}
				i++
			}
			i++
			prev, prevWord = 'a', ""
			continue
		case c == '`':
			i++
			if err := scanTemplate(); err != nil && err != errTemplateExpr {
				return fmt.Errorf("line %d: %v", line, err)
			}
			prev, prevWord = 'a', ""
			continue
		case c == '/' && (strings.IndexByte("(,=:[!&|?{};+-*%<>~^", prev) >= 0 || prevWord == "return" || prevWord == "typeof"):
			// A regex literal.
			i++
			inClass := false
			for i < len(src) && (src[i] != '/' || inClass) {
				switch src[i] {
				case '\\':
					i++
				case '[':
					inClass = true
				case ']':
					inClass = false
				case '\n':
					return fmt.Errorf("line %d: newline in regex", line)
				}
				i++
			}
			i++
			for i < len(src) && isIdent(src[i]) {
				i++
			}
			prev, prevWord = 'a', ""
			continue
		case c == '(' || c == '[' || c == '{':
			stack = append(stack, open{c, line})
		case c == ')' || c == ']' || c == '}':
			if len(stack) == 0 || stack[len(stack)-1].ch != closing[c] {
				return fmt.Errorf("line %d: unexpected %q", line, c)
			}
			stack = stack[:len(stack)-1]
			if c == '}' && len(templates) > 0 && templates[len(templates)-1] == len(stack) {
				templates = templates[:len(templates)-1]
				i++
				if err := scanTemplate(); err != nil && err != errTemplateExpr {
					return fmt.Errorf("line %d: %v", line, err)
				}
				prev, prevWord = 'a', ""
				continue
			}
		}
		if isIdent(c) {
			j := i
			for j < len(src) && isIdent(src[j]) {
				j++
			}
			prevWord, prev = src[i:j], 'a'
			i = j
			continue
		}
		prev, prevWord = c, ""
		i++
	}
	if len(stack) > 0 {
		return fmt.Errorf("unclosed %q opened at line %d", stack[len(stack)-1].ch, stack[len(stack)-1].line)
	}
	return nil
}

var errTemplateExpr = fmt.Errorf("template expression")

// The Evolution view is wired in: first in the sidebar, the default page when
// the loop is on, owner-only POSTs, a pulse that respects reduced motion, and
// no em dash in its text.
func TestEvolutionAssets(t *testing.T) {
	read := func(name string) string {
		b, err := assets.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if !strings.Contains(read("views.js"), `["Workspace",[["evolution","Evolution","loop"]`) {
		t.Error("Evolution is not the first entry of the sidebar")
	}
	js := read("evolution.js")
	for _, want := range []string{
		`getJSON("/console/v1/evolution")`, `"/console/v1/directives"`, `"/console/v1/evolution/promote"`,
		`"/console/v1/evolution/screens/"`, `status?.role==="admin"`, `ev?.on&&bare()`, `location.replace(hash("evolution"))`,
		"Add a prompt", "Promote the tip", "start a round with swarm-selfloop",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("evolution.js lacks %s", want)
		}
	}
	if !regexp.MustCompile(`(?s)prefers-reduced-motion:reduce\)\{\.evo-stage\.latest\{animation:none`).MatchString(read("project.css")) {
		t.Error("the loop pulse ignores prefers-reduced-motion")
	}
	page, err := page(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, "function evolutionView()") {
		t.Error("evolution.js is not in the page")
	}
	if strings.ContainsRune(js, '—') {
		t.Error("evolution.js has an em dash")
	}
}

func TestScriptAssetsAreBalanced(t *testing.T) {
	names := map[string]string{}
	decl := regexp.MustCompile(`(?m)^(?:const|let|var|function|async function)\s+([A-Za-z_$][\w$]*)`)
	for _, name := range scriptFiles {
		src, err := assets.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := scanJS(string(src)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, m := range decl.FindAllStringSubmatch(string(src), -1) {
			if other, ok := names[m[1]]; ok {
				t.Errorf("top-level %s declared in %s and %s", m[1], other, name)
			}
			names[m[1]] = name
		}
	}
	for _, bad := range []string{"let a=(1;", "f(`x${a(}`)", "const s='a\n';", "x={a:[1,2}"} {
		if scanJS(bad) == nil {
			t.Errorf("scanJS accepted %q", bad)
		}
	}
	for _, good := range []string{"a=b/c/d;r=/[/]x\\//g.test(s)", "t=`a${`b${c}`}d`;", "if(x){return /a}/.test(y)}"} {
		if err := scanJS(good); err != nil {
			t.Errorf("scanJS rejected %q: %v", good, err)
		}
	}
}
