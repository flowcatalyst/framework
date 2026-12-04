package mcp

import (
	"errors"
	"net"
	"strings"
)

// MaxResourceLength is the longest canonical resource URI the platform stores (the platform's MCP
// authorization specification, section 2.1).
const MaxResourceLength = 500

// CanonicalResource returns the canonical form of a resource URI (MCP contract section 4.4; the
// platform's MCP authorization specification, section 2.2): the string the platform stores, compares
// and puts in a resource token's aud. The scheme and the host are lower-cased, the default port
// (:443 for https, :80 for http) and a path that is exactly "/" are dropped, and the rest of the
// path is kept as given: resources are compared as strings.
//
// A URI is acceptable when it is https (or http on localhost, 127.0.0.0/8 or [::1]) with a host, no
// user information, no query, no fragment, and at most [MaxResourceLength] characters in canonical
// form. The framework accepts a subset of what the platform accepts, so that its two
// implementations agree without a URI parser: printable ASCII only, a host of letters, digits, '-',
// '.' and '_' or a bracketed IPv6 address, a port of digits, and a path of RFC 3986 path characters
// with well-formed percent-escapes. For every URI it accepts, the result is the platform's
// (conformance/mcp/resource-uris.json).
func CanonicalResource(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("is empty")
	}
	if len(raw) > 2*MaxResourceLength {
		return "", errors.New("is too long")
	}
	for i := range len(raw) {
		if c := raw[i]; c <= 0x20 || c >= 0x7f || c == '\\' {
			return "", errors.New("contains a space, a control character, a backslash or a character outside ASCII")
		}
	}
	if strings.Contains(raw, "#") {
		return "", errors.New("has a fragment")
	}
	if strings.Contains(raw, "?") {
		return "", errors.New("has a query")
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || scheme == "" || strings.ContainsFunc(scheme, func(r rune) bool { return !isLetter(byte(r)) }) {
		return "", errors.New("is not an absolute URI with a host")
	}
	scheme = strings.ToLower(scheme)
	authority, path := rest, ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		authority, path = rest[:i], rest[i:]
	}
	if strings.Contains(authority, "@") {
		return "", errors.New("has user information")
	}
	host, port, ipv6, msg := splitAuthority(authority)
	if msg != "" {
		return "", errors.New(msg)
	}
	if msg := checkPath(path); msg != "" {
		return "", errors.New(msg)
	}
	host = strings.ToLower(host)
	switch scheme {
	case "https":
	case "http":
		if !isLoopbackHost(host) {
			return "", errors.New("must use https (http only on localhost, 127.0.0.1 or [::1])")
		}
	default:
		return "", errors.New("must use https")
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if ipv6 {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	if path == "/" {
		path = ""
	}
	out := scheme + "://" + host + path
	if len(out) > MaxResourceLength {
		return "", errors.New("is longer than 500 characters")
	}
	return out, nil
}

// splitAuthority splits host[:port] or [ipv6][:port]; the message says what is wrong, "" when
// nothing is. The host of a bracketed address is returned without its brackets.
func splitAuthority(authority string) (host, port string, ipv6 bool, msg string) {
	const noHost = "has no usable host"
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 {
			return "", "", false, noHost
		}
		host, after := authority[1:end], authority[end+1:]
		if !strings.Contains(host, ":") || net.ParseIP(host) == nil ||
			strings.ContainsFunc(host, func(r rune) bool { return !isHex(byte(r)) && r != ':' && r != '.' }) {
			return "", "", false, noHost
		}
		if after != "" {
			p, ok := strings.CutPrefix(after, ":")
			if !ok || !digits(p) {
				return "", "", false, "has a malformed port"
			}
			port = p
		}
		return host, port, true, ""
	}
	host, port, hasPort := strings.Cut(authority, ":")
	if host == "" || strings.ContainsFunc(host, func(r rune) bool {
		c := byte(r)
		return !isLetter(c) && !isDigit(c) && c != '-' && c != '.' && c != '_'
	}) {
		return "", "", false, noHost
	}
	if hasPort && !digits(port) {
		return "", "", false, "has a malformed port"
	}
	return host, port, false, ""
}

// checkPath says what is wrong with a path, "" when it is "" or made of "/" and RFC 3986 path
// characters (unreserved, sub-delims, ':', '@') with well-formed percent-escapes.
func checkPath(path string) string {
	for i := 0; i < len(path); i++ {
		c := path[i]
		switch {
		case isLetter(c), isDigit(c), strings.IndexByte("-._~!$&'()*+,;=:@/", c) >= 0:
		case c == '%' && i+2 < len(path) && isHex(path[i+1]) && isHex(path[i+2]):
			i += 2
		case c == '%':
			return "has a malformed percent-escape"
		default:
			return "has a character in its path that must be percent-encoded"
		}
	}
	return ""
}

// isLoopbackHost reports whether host (lower-cased, without brackets) names this machine:
// localhost, 127.0.0.0/8 or ::1, as the platform decides it.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }

func digits(s string) bool {
	for i := range len(s) {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
