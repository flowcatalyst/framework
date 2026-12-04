// Package theme is the server-rendered UI's design tokens (contract server-rendered-ui.md section 18): the
// stable list of the kit's CSS custom properties ([Tokens], embedded from ui-kit/theme/tokens.json), the check of
// an application's theme file ([CheckFile]), and a client's override of token values ([Values]): its strict
// validation and the small stylesheet it renders.
//
//	if err := theme.CheckFile(css); err != nil { ... }          // the application's theme, at build
//	v := theme.Values{Root: map[string]string{"--primary": "#1d4ed8"}, Dark: map[string]string{"--primary": "#60a5fa"}}
//	if p := v.Problem(); p != "" { ... }                         // refused: the whole override
//	css := v.CSS()                                               // ":root{--primary:#1d4ed8}\n.dark{--primary:#60a5fa}\n"
//
// The package imports only the standard library.
package theme

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Kind is what a token's value is.
type Kind string

// The kinds of token.
const (
	Color      Kind = "color"      // a colour
	Background Kind = "background" // a colour or a linear gradient
	Shadow     Kind = "shadow"     // a box shadow, or none
	Length     Kind = "length"     // a non-negative length in px, rem or em
	Number     Kind = "number"     // a line height
	Font       Kind = "font"       // a font-family list
)

// Mode reports whether a token of this kind has a light and a dark value (colour, background and shadow).
func (k Kind) Mode() bool { return k == Color || k == Background || k == Shadow }

// Token is one design token of the list.
type Token struct {
	// Name is the custom property's name, with its leading "--".
	Name string `json:"name"`
	// Kind is what its value is.
	Kind Kind `json:"kind"`
	// Group is where the documentation lists it: semantic, components, shell, charts, shadows, shape, type,
	// spacing or focus.
	Group string `json:"group"`
}

//go:embed tokens.json
var listJSON []byte

var tokens, byName = load()

func load() ([]Token, map[string]Token) {
	var doc struct {
		Tokens []Token `json:"tokens"`
	}
	if err := json.Unmarshal(listJSON, &doc); err != nil {
		panic("theme: tokens.json: " + err.Error())
	}
	m := make(map[string]Token, len(doc.Tokens))
	for _, t := range doc.Tokens {
		m[t.Name] = t
	}
	return doc.Tokens, m
}

// Tokens is the list of tokens, in the order of the documentation.
func Tokens() []Token { return slices.Clone(tokens) }

// Lookup returns the token with the name (with its "--").
func Lookup(name string) (Token, bool) {
	t, ok := byName[name]
	return t, ok
}

// Values is a client's override of token values (contract section 18 rule 9): Root holds the values set on
// :root (the light value of a mode token, the value of any other), Dark the values set on .dark (mode tokens
// only). The json names are the client-setting form's.
type Values struct {
	Root map[string]string `json:"root,omitempty"`
	Dark map[string]string `json:"dark,omitempty"`
}

// Empty reports whether the override sets no token.
func (v Values) Empty() bool { return len(v.Root) == 0 && len(v.Dark) == 0 }

// MaxValueLength is the longest value a client's override may give a token.
const MaxValueLength = 200

// Problem is "" when every name is a listed token and every value passes the strict grammar of its kind
// (contract section 18 rule 11), with a mode token set in Root also set in Dark and no other token in Dark;
// otherwise it says what is wrong, naming the token but never repeating the value. One problem refuses the
// whole override. It has the signature of a client setting's rule.
func (v Values) Problem() string {
	for _, name := range slices.Sorted(maps.Keys(v.Root)) {
		t, ok := Lookup(name)
		if !ok {
			return fmt.Sprintf("%q is not a design token", name)
		}
		if p := CheckValue(name, v.Root[name]); p != "" {
			return p
		}
		if _, dark := v.Dark[name]; t.Kind.Mode() && !dark {
			return fmt.Sprintf("%s is set for the light mode but not for the dark one", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(v.Dark)) {
		t, ok := Lookup(name)
		if !ok {
			return fmt.Sprintf("%q is not a design token", name)
		}
		if !t.Kind.Mode() {
			return fmt.Sprintf("%s does not change with the mode: set it in root only", name)
		}
		if p := CheckValue(name, v.Dark[name]); p != "" {
			return p
		}
	}
	return ""
}

// CSS is the override's stylesheet: ":root{...}" with the Root values and ".dark{...}" with the Dark ones, each
// declaration "name:value", sorted by name and joined by ";", each rule on its own line and left out when
// empty. Call it only for values whose [Values.Problem] is "": it panics otherwise, so an unchecked value never
// becomes CSS.
func (v Values) CSS() string {
	if p := v.Problem(); p != "" {
		panic("theme: CSS of an override that is refused: " + p)
	}
	var b strings.Builder
	rule := func(selector string, m map[string]string) {
		if len(m) == 0 {
			return
		}
		b.WriteString(selector + "{")
		for i, name := range slices.Sorted(maps.Keys(m)) {
			if i > 0 {
				b.WriteByte(';')
			}
			b.WriteString(name + ":" + m[name])
		}
		b.WriteString("}\n")
	}
	rule(":root", v.Root)
	rule(".dark", v.Dark)
	return b.String()
}

// CheckValue is "" when value passes the strict grammar of the named token's kind (contract section 18 rule 11),
// otherwise what is wrong (naming the token, not repeating the value).
func CheckValue(name, value string) string {
	t, ok := Lookup(name)
	if !ok {
		return fmt.Sprintf("%q is not a design token", name)
	}
	if value == "" || len(value) > MaxValueLength {
		return fmt.Sprintf("the value of %s must have 1 to %d characters", name, MaxValueLength)
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] > 0x7e {
			return fmt.Sprintf("the value of %s may only have printable ASCII characters", name)
		}
	}
	var good bool
	switch t.Kind {
	case Color:
		good = isColor(value)
	case Background:
		good = isColor(value) || isGradient(value)
	case Shadow:
		good = isShadow(value)
	case Length:
		good = isLength(value)
	case Number:
		good = isNumber(value)
	case Font:
		good = isFont(value)
	}
	if !good {
		return fmt.Sprintf("the value of %s is not a %s the kit accepts", name, t.Kind)
	}
	return ""
}

var (
	hexColor   = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	colorFunc  = regexp.MustCompile(`^(rgb|rgba|hsl|hsla|oklch|oklab|lab|lch)\(([^()]*)\)$`)
	component  = regexp.MustCompile(`^(none|[+-]?(\d+(\.\d+)?|\.\d+)(%|deg|rad|grad|turn)?)$`)
	lengthRe   = regexp.MustCompile(`^(0|(\d+(\.\d+)?|\.\d+)(px|rem|em))$`)
	signedLen  = regexp.MustCompile(`^(0|-?(\d+(\.\d+)?|\.\d+)(px|rem|em))$`)
	numberRe   = regexp.MustCompile(`^(\d+(\.\d+)?|\.\d+)$`)
	angleRe    = regexp.MustCompile(`^[+-]?(\d+(\.\d+)?|\.\d+)deg$`)
	sideRe     = regexp.MustCompile(`^to (left|right|top|bottom)( (left|right|top|bottom))?$`)
	percentRe  = regexp.MustCompile(`^(\d+(\.\d+)?|\.\d+)%$`)
	quotedFam  = regexp.MustCompile(`^"[A-Za-z0-9 _-]{1,64}"$`)
	wordsFam   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*( [A-Za-z][A-Za-z0-9-]*){0,3}$`)
	gradientRe = regexp.MustCompile(`^linear-gradient\((.*)\)$`)
)

func isColor(v string) bool {
	if v == "transparent" || hexColor.MatchString(v) {
		return true
	}
	m := colorFunc.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	inner := m[2]
	var parts []string
	if main, alpha, slash := strings.Cut(inner, "/"); slash {
		parts = fields(main)
		if len(parts) != 3 {
			return false
		}
		a := fields(alpha)
		if len(a) != 1 {
			return false
		}
		parts = append(parts, a...)
	} else {
		parts = fields(inner)
		if len(parts) != 3 && len(parts) != 4 {
			return false
		}
	}
	for _, p := range parts {
		if !component.MatchString(p) {
			return false
		}
	}
	return true
}

// fields splits a colour function's arguments on spaces and commas.
func fields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' })
}

// splitTop splits s on sep where it is outside parentheses; ok is false when the parentheses do not balance.
func splitTop(s string, sep byte) ([]string, bool) {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return nil, false
			}
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	if depth != 0 {
		return nil, false
	}
	return append(out, s[start:]), true
}

func isGradient(v string) bool {
	m := gradientRe.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	parts, ok := splitTop(m[1], ',')
	if !ok || len(parts) < 3 || len(parts) > 6 {
		return false
	}
	dir := strings.TrimSpace(parts[0])
	if !angleRe.MatchString(dir) && !sideRe.MatchString(dir) {
		return false
	}
	for _, stop := range parts[1:] {
		stop = strings.TrimSpace(stop)
		if isColor(stop) {
			continue
		}
		i := strings.LastIndexByte(stop, ' ')
		if i < 0 || !percentRe.MatchString(stop[i+1:]) || !isColor(stop[:i]) {
			return false
		}
	}
	return true
}

func isShadow(v string) bool {
	if v == "none" {
		return true
	}
	shadows, ok := splitTop(v, ',')
	if !ok || len(shadows) > 4 {
		return false
	}
	for _, sh := range shadows {
		words, ok := splitTop(strings.TrimSpace(sh), ' ')
		if !ok || len(words) == 0 {
			return false
		}
		if words[0] == "inset" {
			words = words[1:]
		}
		// The colour is last; it may have spaces inside its parentheses, which splitTop kept together.
		if len(words) < 3 || len(words) > 5 || !isColor(words[len(words)-1]) {
			return false
		}
		for _, w := range words[:len(words)-1] {
			if !signedLen.MatchString(w) {
				return false
			}
		}
	}
	return true
}

func isLength(v string) bool {
	if !lengthRe.MatchString(v) {
		return false
	}
	n, err := strconv.ParseFloat(strings.TrimRight(v, "pxrem"), 64)
	return err == nil && n < 10000
}

func isNumber(v string) bool {
	if !numberRe.MatchString(v) {
		return false
	}
	n, err := strconv.ParseFloat(v, 64)
	return err == nil && n < 100
}

func isFont(v string) bool {
	families := strings.Split(v, ",")
	if len(families) > 8 {
		return false
	}
	for i, f := range families {
		if i > 0 {
			f = strings.TrimPrefix(f, " ")
		}
		if !quotedFam.MatchString(f) && !wordsFam.MatchString(f) {
			return false
		}
	}
	return true
}
