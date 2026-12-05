package database

import "strings"

// scrubSQL replaces inline SQL string, dollar-quoted, hex/bit and standalone numeric literals
// with '?' as defense-in-depth before recording db.query.text on a span, while preserving
// positional placeholders ($1, $2), double-quoted identifiers, identifier digits (col1) and SQL
// comments (-- name: GetOrder :one).
func scrubSQL(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '-' && i+1 < n && sql[i+1] == '-':
			// Single-line comment: preserve (includes "-- name: Foo :one").
			end := i + 2
			for end < n && sql[end] != '\n' {
				end++
			}
			b.WriteString(sql[i:end])
			i = end

		case c == '/' && i+1 < n && sql[i+1] == '*':
			// Block comment (supports PostgreSQL nesting): preserve.
			depth := 1
			end := i + 2
			for end < n && depth > 0 {
				switch {
				case sql[end] == '/' && end+1 < n && sql[end+1] == '*':
					depth++
					end += 2
				case sql[end] == '*' && end+1 < n && sql[end+1] == '/':
					depth--
					end += 2
				default:
					end++
				}
			}
			b.WriteString(sql[i:end])
			i = end

		case c == '"':
			// Double-quoted identifier: preserve.
			end := i + 1
			for end < n {
				if sql[end] == '"' {
					end++
					if end < n && sql[end] == '"' {
						end++
						continue
					}
					break
				}
				end++
			}
			b.WriteString(sql[i:end])
			i = end

		case c == '\'':
			b.WriteByte('?')
			i = skipSingleQuoted(sql, i+1, false)

		case isStringPrefix(sql, i):
			// E'...', B'...', X'...', N'...', U&'...'
			prefixLen := 1
			escape := c == 'e' || c == 'E'
			if (c == 'u' || c == 'U') && i+2 < n && sql[i+1] == '&' && sql[i+2] == '\'' {
				prefixLen = 2
			}
			b.WriteByte('?')
			i = skipSingleQuoted(sql, i+prefixLen+1, escape)

		case c == '$':
			// Positional parameter ($1, $2) vs dollar-quoted string ($$...$$ or $tag$...$tag$).
			if i+1 < n && isDigit(sql[i+1]) {
				end := i + 2
				for end < n && isDigit(sql[end]) {
					end++
				}
				b.WriteString(sql[i:end])
				i = end
			} else if tagEnd, ok := dollarTagEnd(sql, i); ok {
				tag := sql[i : tagEnd+1]
				if closeIdx := strings.Index(sql[tagEnd+1:], tag); closeIdx >= 0 {
					b.WriteByte('?')
					i = tagEnd + 1 + closeIdx + len(tag)
				} else {
					b.WriteByte('?')
					i = n
				}
			} else {
				b.WriteByte(c)
				i++
			}

		case isDigit(c) && (i == 0 || !isIdentChar(sql[i-1]) && sql[i-1] != '.'):
			// Standalone numeric literal (integer, decimal, hex, scientific).
			b.WriteByte('?')
			i = skipNumber(sql, i)

		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func isStringPrefix(sql string, i int) bool {
	if i > 0 && isIdentChar(sql[i-1]) {
		return false
	}
	c := sql[i]
	if (c == 'e' || c == 'E' || c == 'b' || c == 'B' || c == 'x' || c == 'X' || c == 'n' || c == 'N') &&
		i+1 < len(sql) && sql[i+1] == '\'' {
		return true
	}
	if (c == 'u' || c == 'U') && i+2 < len(sql) && sql[i+1] == '&' && sql[i+2] == '\'' {
		return true
	}
	return false
}

func skipSingleQuoted(sql string, i int, backslashEscape bool) int {
	n := len(sql)
	for i < n {
		if backslashEscape && sql[i] == '\\' && i+1 < n {
			i += 2
			continue
		}
		if sql[i] == '\'' {
			i++
			if i < n && sql[i] == '\'' {
				i++
				continue
			}
			return i
		}
		i++
	}
	return n
}

func dollarTagEnd(sql string, start int) (int, bool) {
	n := len(sql)
	if start+1 >= n {
		return 0, false
	}
	if sql[start+1] == '$' {
		return start + 1, true
	}
	if !isLetter(sql[start+1]) && sql[start+1] != '_' {
		return 0, false
	}
	for j := start + 2; j < n; j++ {
		if sql[j] == '$' {
			return j, true
		}
		if !isIdentChar(sql[j]) {
			return 0, false
		}
	}
	return 0, false
}

func skipNumber(sql string, i int) int {
	n := len(sql)
	if sql[i] == '0' && i+1 < n && (sql[i+1] == 'x' || sql[i+1] == 'X') {
		i += 2
		for i < n && (isHexDigit(sql[i]) || sql[i] == '_') {
			i++
		}
		return i
	}
	for i < n && (isDigit(sql[i]) || sql[i] == '_') {
		i++
	}
	if i < n && sql[i] == '.' {
		i++
		for i < n && (isDigit(sql[i]) || sql[i] == '_') {
			i++
		}
	}
	if i < n && (sql[i] == 'e' || sql[i] == 'E') {
		next := i + 1
		if next < n && (sql[next] == '+' || sql[next] == '-') {
			next++
		}
		if next < n && isDigit(sql[next]) {
			i = next + 1
			for i < n && (isDigit(sql[i]) || sql[i] == '_') {
				i++
			}
		}
	}
	return i
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHexDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isIdentChar(c byte) bool {
	return isLetter(c) || isDigit(c) || c == '_' || c == '$'
}
