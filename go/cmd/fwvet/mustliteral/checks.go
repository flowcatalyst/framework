package mustliteral

import (
	"fmt"
	"strings"

	"github.com/flowcatalyst/framework/go/decimal"
	"github.com/flowcatalyst/framework/go/event"
	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/locks"
	"github.com/flowcatalyst/framework/go/money"
	"github.com/flowcatalyst/framework/go/secrets"
	"github.com/flowcatalyst/framework/go/units"
	"github.com/flowcatalyst/framework/go/usecase"
)

// checks maps each single-argument framework Must... function to the Parse... function it wraps.
// A single-argument Must... function missing here is reported where it is called, so the table
// cannot fall behind.
var checks = map[string]func(string) error{
	"github.com/flowcatalyst/framework/go/fw.MustClientID":        errOf(fw.ParseClientID),
	"github.com/flowcatalyst/framework/go/fw.MustPrincipalID":     errOf(fw.ParsePrincipalID),
	"github.com/flowcatalyst/framework/go/fw.MustApplicationCode": errOf(fw.ParseApplicationCode),
	"github.com/flowcatalyst/framework/go/fw.MustCorrelationID":   errOf(fw.ParseCorrelationID),
	"github.com/flowcatalyst/framework/go/fw.MustCausationID":     errOf(fw.ParseCausationID),
	"github.com/flowcatalyst/framework/go/fw.MustExecutionID":     errOf(fw.ParseExecutionID),
	"github.com/flowcatalyst/framework/go/fw.MustPermission":      errOf(fw.ParsePermission),
	"github.com/flowcatalyst/framework/go/fw.MustIDPrefix":        errOf(fw.ParseIDPrefix),
	"github.com/flowcatalyst/framework/go/event.MustType":         errOf(event.ParseType),
	"github.com/flowcatalyst/framework/go/usecase.MustName":       errOf(usecase.ParseName),
	"github.com/flowcatalyst/framework/go/usecase.MustErrorCode":  errOf(usecase.ParseErrorCode),
	"github.com/flowcatalyst/framework/go/locks.MustServiceKey":   errOf(locks.ServiceKey),
	"github.com/flowcatalyst/framework/go/secrets.MustParseRef":   errOf(secrets.ParseRef),
	"github.com/flowcatalyst/framework/go/decimal.MustParse":      errOf(decimal.Parse),
	"github.com/flowcatalyst/framework/go/money.MustCurrency":     errOf(money.CurrencyOf),
	"github.com/flowcatalyst/framework/go/units.MustParse":        errOf(units.Parse),
	"github.com/flowcatalyst/framework/go/id.Must":                checkPrefixedID,
}

func checkPrefixedID(s string) error {
	prefix, tail, ok := strings.Cut(s, "_")
	if !ok {
		return fmt.Errorf("%q is not <prefix>_<TSID>", s)
	}
	if _, err := fw.ParseIDPrefix(prefix); err != nil {
		return err
	}
	if !fw.CanonicalTSID(tail) {
		return fmt.Errorf("%q does not end with a canonical 13-character TSID", s)
	}
	return nil
}

// checks2 maps two-string-argument framework Must... functions to the Parse... function they wrap.
var checks2 = map[string]func(string, string) error{
	"github.com/flowcatalyst/framework/go/money.MustParse":         errOf2(money.Parse),
	"github.com/flowcatalyst/framework/go/units.MustParseQuantity": errOf2(units.ParseQuantity),
}

func errOf[T any](parse func(string) (T, error)) func(string) error {
	return func(s string) error {
		_, err := parse(s)
		return err
	}
}

func errOf2[T any](parse func(string, string) (T, error)) func(string, string) error {
	return func(a, b string) error {
		_, err := parse(a, b)
		return err
	}
}
