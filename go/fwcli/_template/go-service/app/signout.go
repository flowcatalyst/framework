package app

import "github.com/a-h/templ"

// signOut goes on the shell's Sign Out form. /auth/logout is a JSON operation: it ends the session
// and answers {loggedOut, endSessionUrl}. Datastar posts the form, takes the answer as signals, and
// the effect sends the browser to the platform's end-session address (or home when there is none).
var signOut = templ.Attributes{
	"data-signals__ifmissing": "{loggedOut: false, endSessionUrl: ''}",
	"data-on:submit__prevent": "@post(el.action, {contentType: 'json'})",
	"data-effect":             "$loggedOut && window.location.assign($endSessionUrl || '/')",
}
