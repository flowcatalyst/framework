package metering

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The bounds of a meter's definition (contract section 2; the platform's sync refuses beyond them).
const (
	// MaxCodeLength is the longest meter code, in characters.
	MaxCodeLength = 255
	// MaxNameLength is the longest meter name, in characters.
	MaxNameLength = 100
	// MaxDescriptionLength is the longest meter description, in characters.
	MaxDescriptionLength = 1000
)

var (
	// codePattern is the four-segment code of an event type, each segment [a-z][a-z0-9-]*:
	// {application}:{subdomain}:{aggregate}:{meter}.
	codePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*:[a-z][a-z0-9-]*:[a-z][a-z0-9-]*:[a-z][a-z0-9-]*$`)
	unitPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// meterSpec is what a meter says.
type meterSpec struct {
	code, unit, name, description string
}

// Meter is a meter: a named quantity that adds up, declared once as a package-level value with
// [NewMeter] and given to [Declare]. Its code and its unit never change once usage is recorded on
// it: the platform refuses a sync that changes a unit (METER_UNIT_CHANGED), and a new unit is a new
// meter.
type Meter struct{ spec *meterSpec }

// NewMeter declares a meter (contract section 2).
//
//   - code is {application}:{subdomain}:{aggregate}:{meter}, each segment [a-z][a-z0-9-]*, at most
//     255 characters, the first segment the application's code on the platform, for example
//     "orders:fulfilment:shipment:dispatched";
//   - unit is a label, [a-z][a-z0-9-]{0,31}, such as "count", "bytes" or "pages", shown on
//     statements and never converted;
//   - name (1 to 100 characters) and description (at most 1000) are for the operator's pages and the
//     statement.
//
// NewMeter never fails: a malformed meter, a code of another application and two meters with one
// code are start-up problems of [Build], reported together.
func NewMeter(code, unit, name, description string) Meter {
	return Meter{spec: &meterSpec{code: code, unit: unit, name: name, description: description}}
}

// Code returns the meter's code, "" for the zero Meter.
func (m Meter) Code() string {
	if m.spec == nil {
		return ""
	}
	return m.spec.code
}

// Unit returns the meter's unit, "" for the zero Meter.
func (m Meter) Unit() string {
	if m.spec == nil {
		return ""
	}
	return m.spec.unit
}

// IsZero reports whether m is the zero Meter, which no operation accepts.
func (m Meter) IsZero() bool { return m.spec == nil }

// Definition is a meter as the sync sends it to the platform
// (POST /api/applications/{application}/meters/sync).
type Definition struct {
	Code, Name, Description, Unit string
}

func (s *meterSpec) definition() Definition {
	return Definition{Code: s.code, Name: s.name, Description: s.description, Unit: s.unit}
}

// problems is what is wrong with the meter on its own; app is the application's code ("" when it is
// not known yet).
func (s *meterSpec) problems(app string) []string {
	var out []string
	if len(s.code) > MaxCodeLength || !codePattern.MatchString(s.code) {
		out = append(out, fmt.Sprintf("the code must be {application}:{subdomain}:{aggregate}:{meter}, each segment [a-z][a-z0-9-]*, at most %d characters", MaxCodeLength))
	} else if first, _, _ := strings.Cut(s.code, ":"); app != "" && first != app {
		out = append(out, "the code names the application '"+first+"', not this application's '"+app+"': an application records only on its own meters")
	}
	if !unitPattern.MatchString(s.unit) {
		out = append(out, fmt.Sprintf("the unit %q must match [a-z][a-z0-9-]{0,31}, such as count, bytes or pages", s.unit))
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(s.name)); n == 0 || utf8.RuneCountInString(s.name) > MaxNameLength {
		out = append(out, fmt.Sprintf("the name is 1 to %d characters", MaxNameLength))
	}
	if utf8.RuneCountInString(s.description) > MaxDescriptionLength {
		out = append(out, fmt.Sprintf("the description is at most %d characters", MaxDescriptionLength))
	}
	return out
}
