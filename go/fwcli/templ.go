package fwcli

import (
	"regexp"
	"strconv"
	"strings"
)

// templPosition is a position templ writes into its generated code: the line (from 1) and the
// column (a byte offset) in the .templ file, of an expression's end.
var templPosition = regexp.MustCompile("(FileName: `[^`]+`, Line: )([0-9]+)(, Col: )([0-9]+)")

// fixTemplColumns moves the columns in a generated *_templ.go to where they are after the
// replacement: a token before the position on its line makes the line longer or shorter. With the
// columns moved, the file is what templ generate writes for the replaced .templ, which the
// service's make check compares. source is the template's .templ file before the replacement.
func fixTemplColumns(generated, source string, rep *strings.Replacer) string {
	lines := strings.Split(source, "\n")
	return templPosition.ReplaceAllStringFunc(generated, func(m string) string {
		parts := templPosition.FindStringSubmatch(m)
		line, err1 := strconv.Atoi(parts[2])
		col, err2 := strconv.Atoi(parts[4])
		if err1 != nil || err2 != nil || line < 1 || line > len(lines) || col > len(lines[line-1]) {
			return m
		}
		moved := len(rep.Replace(lines[line-1][:col]))
		return parts[1] + parts[2] + parts[3] + strconv.Itoa(moved)
	})
}
