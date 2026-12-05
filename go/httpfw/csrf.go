package httpfw

import (
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// CSRFGuard applies the platform's F16 rules for unsafe requests (sessions-and-login contract
// section 7.2). There is no synchronizer token: Fetch Metadata, the Origin check, SameSite=Lax and
// JSON-only bodies leave nothing for one to add. No CORS is configured anywhere in the framework,
// so no credentialed cross-origin request is ever permitted.
//
// [SessionsGuard] is applied by the sessions module to every unsafe request authenticated by the
// session cookie; [PublicFormGuard] is the variant for an application's own public unsafe routes (a
// sign-up form).
type CSRFGuard struct {
	origin                  string
	refuseWithoutProvenance bool
	honourFormRoutes        bool // only SessionsGuard: a route registered with AcceptForms may carry a form body
}

// SessionsGuard returns the guard for cookie-authenticated requests: Sec-Fetch-Site must be
// same-origin or none, else Origin must be the origin of publicBaseURL, and a request with neither
// header is refused (403 CROSS_ORIGIN_REQUEST); then a body must be JSON (415), or, on a route
// registered with [AcceptForms], JSON or a form (application/x-www-form-urlencoded,
// multipart/form-data).
func SessionsGuard(publicBaseURL *url.URL) *CSRFGuard {
	return &CSRFGuard{origin: OriginOf(publicBaseURL), refuseWithoutProvenance: true, honourFormRoutes: true}
}

// PublicFormGuard returns the guard for an application's public unsafe routes (the platform's
// CredentialCSRF rule): the provenance check as above, but a request with neither header passes,
// and the body must be JSON for every caller.
func PublicFormGuard(publicBaseURL *url.URL) *CSRFGuard {
	return &CSRFGuard{origin: OriginOf(publicBaseURL)}
}

// Check applies the rules to a request; a safe method (GET, HEAD, OPTIONS) always passes. It
// returns 403 CROSS_ORIGIN_REQUEST or 415 UNSUPPORTED_MEDIA_TYPE errors; a refusal is logged at
// INFO with the method, the path and the two header values (cut and cleaned).
func (g *CSRFGuard) Check(r *http.Request) error {
	if !UnsafeMethod(r.Method) {
		return nil
	}
	site := r.Header.Get("Sec-Fetch-Site")
	sent := r.Header.Get("Origin")
	var allowed bool
	switch {
	case len(r.Header.Values("Sec-Fetch-Site")) > 0: // present, even empty: an empty value is not "none"

		s := strings.ToLower(strings.TrimSpace(site))
		allowed = s == "same-origin" || s == "none"
	case sent != "":
		allowed = g.origin == normalisedOrigin(sent)
	default:
		allowed = !g.refuseWithoutProvenance
	}
	if !allowed {
		if st, ok := r.Context().Value(stateKey{}).(*reqState); ok {
			st.logger.InfoContext(r.Context(), "refused a cross-origin request", slog.String("method", r.Method),
				slog.String("path", r.URL.Path), slog.String("sec_fetch_site", logSafe(site)), slog.String("origin", logSafe(sent)))
		}
		return NewError(http.StatusForbidden, "CROSS_ORIGIN_REQUEST", "cross-origin requests are not allowed here")
	}
	if hasBody(r) && !g.bodyAllowed(r) {
		return NewError(http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "content type must be application/json")
	}
	return nil
}

// Middleware is the guard as route or global middleware, for public routes.
func (g *CSRFGuard) Middleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			if err := g.Check(r); err != nil {
				return err
			}
			return next(w, r)
		}
	}
}

// UnsafeMethod reports whether a method changes state in the CSRF sense: anything but GET, HEAD
// and OPTIONS.
func UnsafeMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// hasBody reports a request that has a body: a declared length above zero, a Content-Length header
// above zero (or that cannot be read), or a Transfer-Encoding.
func hasBody(r *http.Request) bool {
	if r.ContentLength > 0 {
		return true
	}
	if length := r.Header.Get("Content-Length"); length != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(length), 10, 64)
		if err != nil || n > 0 {
			return true
		}
	}
	return r.Header.Get("Transfer-Encoding") != "" || len(r.TransferEncoding) > 0
}

// isJSON accepts application/json and application/*+json.
func isJSON(contentType string) bool {
	if contentType == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		media = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	}
	return media == "application/json" || (strings.HasPrefix(media, "application/") && strings.HasSuffix(media, "+json"))
}

// bodyAllowed reports whether the request's media type may carry a body: JSON always; a form
// (application/x-www-form-urlencoded, multipart/form-data) only for the sessions guard, and only on a
// route registered with [AcceptForms].
func (g *CSRFGuard) bodyAllowed(r *http.Request) bool {
	contentType := r.Header.Get("Content-Type")
	return isJSON(contentType) || (g.honourFormRoutes && onFormRoute(r) && isForm(contentType))
}

// onFormRoute reports whether the dispatcher matched a route registered with [AcceptForms].
func onFormRoute(r *http.Request) bool {
	st, ok := r.Context().Value(stateKey{}).(*reqState)
	return ok && st.acceptForms
}

// isForm accepts application/x-www-form-urlencoded and multipart/form-data, and nothing else (an
// unparseable value is not a form).
func isForm(contentType string) bool {
	media, _, err := mime.ParseMediaType(contentType)
	return err == nil && (media == "application/x-www-form-urlencoded" || media == "multipart/form-data")
}

// OriginOf is the origin of a URL as browsers compare it: scheme and host in lower case, and the
// port unless it is the scheme's default.
func OriginOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + port
}

// normalisedOrigin parses an Origin header value; "" when it is not an origin (no scheme or host,
// or a path), which never equals a configured one.
func normalisedOrigin(value string) string {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Scheme == "" || u.Hostname() == "" || u.Path != "" {
		return ""
	}
	return OriginOf(u)
}

// logSafe cuts a header value to 100 characters and replaces control characters, for a log line.
func logSafe(value string) string {
	if value == "" {
		return "-"
	}
	if len(value) > 100 {
		value = value[:100]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, value)
}
