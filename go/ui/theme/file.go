package theme

import (
	"fmt"
	"strings"
)

// MaxFileValueLength is the longest value an application's theme file may give a token.
const MaxFileValueLength = 1000

// CheckFile checks an application's theme file (contract section 18 rule 7): at most a ":root" rule and a
// ".dark" rule, each once, holding only declarations of listed tokens, each token once per rule; comments
// allowed, nothing else (no other selector, no at-rule, no "!important", no ordinary property); a non-mode
// token only in ":root"; a mode token set in ":root" also set in ".dark". A value is the application's own CSS
// (var() and color-mix() included) but not empty, at most [MaxFileValueLength] characters, without "<", "\",
// "@", "!", braces or a ";" outside parentheses and quotes, and with its parentheses and quotes balanced. The
// error names the line and the rule.
func CheckFile(css []byte) error {
	p := fileParser{s: string(css), line: 1}
	rules := map[string]map[string]bool{}
	for {
		if err := p.space(); err != nil {
			return err
		}
		if p.done() {
			break
		}
		at := p.line
		selector, err := p.selector()
		if err != nil {
			return err
		}
		if _, twice := rules[selector]; twice {
			return fmt.Errorf("theme: line %d: %s appears twice; give each rule once", at, selector)
		}
		names, err := p.declarations(selector)
		if err != nil {
			return err
		}
		rules[selector] = names
	}
	for name := range rules[":root"] {
		if t, _ := Lookup(name); t.Kind.Mode() && !rules[".dark"][name] {
			return fmt.Errorf("theme: %s is set on :root but not on .dark: a light value without a dark one shows in dark mode too", name)
		}
	}
	return nil
}

type fileParser struct {
	s    string
	i    int
	line int
}

func (p *fileParser) done() bool { return p.i >= len(p.s) }

func (p *fileParser) advance(n int) {
	p.line += strings.Count(p.s[p.i:p.i+n], "\n")
	p.i += n
}

// space skips white space and comments.
func (p *fileParser) space() error {
	for !p.done() {
		switch c := p.s[p.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			p.advance(1)
		case strings.HasPrefix(p.s[p.i:], "/*"):
			end := strings.Index(p.s[p.i+2:], "*/")
			if end < 0 {
				return fmt.Errorf("theme: line %d: a comment is not closed", p.line)
			}
			p.advance(end + 4)
		default:
			return nil
		}
	}
	return nil
}

// selector reads a rule's selector and its opening brace.
func (p *fileParser) selector() (string, error) {
	start, at := p.i, p.line
	for !p.done() && p.s[p.i] != '{' {
		switch p.s[p.i] {
		case '@':
			return "", fmt.Errorf("theme: line %d: at-rules are not allowed in a theme", p.line)
		case '}', ';':
			return "", fmt.Errorf("theme: line %d: expected :root { or .dark {", p.line)
		}
		p.advance(1)
	}
	if p.done() {
		return "", fmt.Errorf("theme: line %d: expected :root { or .dark {", at)
	}
	sel := strings.TrimSpace(p.s[start:p.i])
	p.advance(1)
	if sel != ":root" && sel != ".dark" {
		return "", fmt.Errorf("theme: line %d: the selector %q is not allowed: a theme has only :root and .dark", at, sel)
	}
	return sel, nil
}

// declarations reads a rule's declarations up to its closing brace.
func (p *fileParser) declarations(selector string) (map[string]bool, error) {
	names := map[string]bool{}
	for {
		if err := p.space(); err != nil {
			return nil, err
		}
		if p.done() {
			return nil, fmt.Errorf("theme: line %d: the %s rule is not closed", p.line, selector)
		}
		if p.s[p.i] == '}' {
			p.advance(1)
			return names, nil
		}
		at := p.line
		name, err := p.name()
		if err != nil {
			return nil, err
		}
		t, ok := Lookup(name)
		if !ok {
			return nil, fmt.Errorf("theme: line %d: %s is not a design token", at, name)
		}
		if names[name] {
			return nil, fmt.Errorf("theme: line %d: %s is set twice in %s", at, name, selector)
		}
		if selector == ".dark" && !t.Kind.Mode() {
			return nil, fmt.Errorf("theme: line %d: %s does not change with the mode: set it on :root only", at, name)
		}
		if err := p.value(name); err != nil {
			return nil, err
		}
		names[name] = true
	}
}

// name reads a declaration's property name and its colon.
func (p *fileParser) name() (string, error) {
	start := p.i
	for !p.done() && p.s[p.i] != ':' && p.s[p.i] != ';' && p.s[p.i] != '}' {
		p.advance(1)
	}
	name := strings.TrimSpace(p.s[start:p.i])
	if p.done() || p.s[p.i] != ':' {
		return "", fmt.Errorf("theme: line %d: expected a declaration (--token: value)", p.line)
	}
	if !strings.HasPrefix(name, "--") {
		return "", fmt.Errorf("theme: line %d: %q is not a custom property: a theme sets design tokens only", p.line, name)
	}
	p.advance(1)
	return name, nil
}

// value reads a declaration's value up to its ";" or the rule's "}" (which it leaves).
func (p *fileParser) value(name string) error {
	start, at := p.i, p.line
	depth, quote := 0, byte(0)
	for {
		if p.done() {
			return fmt.Errorf("theme: line %d: the value of %s is not closed", at, name)
		}
		c := p.s[p.i]
		switch {
		case c == '<' || c == '\\' || c == '@' || c == '!' || c == '{':
			return fmt.Errorf("theme: line %d: the value of %s has %q, which a theme value may not have", p.line, name, c)
		case quote != 0:
			switch c {
			case quote:
				quote = 0
			case '\n':
				return fmt.Errorf("theme: line %d: a quote in the value of %s is not closed", at, name)
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth < 0 {
				return fmt.Errorf("theme: line %d: the parentheses of %s do not balance", p.line, name)
			}
		case c == '}' && depth > 0:
			return fmt.Errorf("theme: line %d: the parentheses of %s do not balance", p.line, name)
		case (c == ';' || c == '}') && depth == 0:
			v := strings.TrimSpace(p.s[start:p.i])
			if v == "" || len(v) > MaxFileValueLength {
				return fmt.Errorf("theme: line %d: the value of %s must have 1 to %d characters", at, name, MaxFileValueLength)
			}
			if strings.Contains(v, "/*") {
				return fmt.Errorf("theme: line %d: a comment inside the value of %s", at, name)
			}
			if c == ';' {
				p.advance(1)
			}
			return nil
		}
		p.advance(1)
	}
}
