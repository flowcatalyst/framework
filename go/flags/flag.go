package flags

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ModuleID is the feature-flags module's id.
const ModuleID = "flags"

// MaxDescriptionLength is the longest flag description accepted.
const MaxDescriptionLength = 500

var (
	keyPattern       = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,99}$`)
	enumValuePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
)

// IsValidKey reports whether key satisfies the flag key grammar ^[a-z][a-z0-9._-]{0,99}$.
func IsValidKey(key string) bool { return keyPattern.MatchString(key) }

// IsValidEnumValue reports whether value satisfies the enum variant grammar ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$.
func IsValidEnumValue(value string) bool { return enumValuePattern.MatchString(value) }

// ValueType is the constrained kind of value a feature flag holds (owner ruling 2026-12-01: BOOL
// and closed ENUM only).
type ValueType string

// Value types.
const (
	ValueBool ValueType = "BOOL"
	ValueEnum ValueType = "ENUM"
)

// ParseValueType parses a value type strictly.
func ParseValueType(raw string) (ValueType, bool) {
	switch ValueType(raw) {
	case ValueBool:
		return ValueBool, true
	case ValueEnum:
		return ValueEnum, true
	}
	return "", false
}

// Lifecycle records the expected lifetime of a flag so temporary release flags do not linger.
type Lifecycle string

// Lifecycle kinds.
const (
	LifecycleRelease    Lifecycle = "RELEASE"
	LifecycleExperiment Lifecycle = "EXPERIMENT"
	LifecycleKillSwitch Lifecycle = "KILL_SWITCH"
	LifecyclePermanent  Lifecycle = "PERMANENT"
)

// ParseLifecycle parses a lifecycle strictly.
func ParseLifecycle(raw string) (Lifecycle, bool) {
	switch Lifecycle(raw) {
	case LifecycleRelease:
		return LifecycleRelease, true
	case LifecycleExperiment:
		return LifecycleExperiment, true
	case LifecycleKillSwitch:
		return LifecycleKillSwitch, true
	case LifecyclePermanent:
		return LifecyclePermanent, true
	}
	return "", false
}

// Governance says who may mutate a flag's client overrides.
type Governance string

// Governance kinds.
const (
	// GovernanceOperatorsOnly restricts all mutations to ANCHOR platform operators (the default).
	GovernanceOperatorsOnly Governance = "OPERATORS_ONLY"
	// GovernanceClientManaged allows client administrators to toggle unlocked overrides for their
	// own client while operators retain master kill-switch, global and lock authority.
	GovernanceClientManaged Governance = "CLIENT_MANAGED"
)

// ParseGovernance parses a governance level strictly.
func ParseGovernance(raw string) (Governance, bool) {
	switch Governance(raw) {
	case GovernanceOperatorsOnly:
		return GovernanceOperatorsOnly, true
	case GovernanceClientManaged:
		return GovernanceClientManaged, true
	}
	return "", false
}

// Definition is the type-erased, immutable code declaration of one feature flag.
type Definition struct {
	Key            string
	ValueType      ValueType
	AllowedValues  []string
	DefaultBool    bool
	DefaultEnum    string
	Description    string
	Lifecycle      Lifecycle
	Governance     Governance
	ExposeToClient bool
	ReviewAfter    string // optional YYYY-MM-DD
}

// DefaultAny returns the code-declared default as a JSON-compatible bool or string.
func (d Definition) DefaultAny() any {
	switch d.ValueType {
	case ValueBool:
		return d.DefaultBool
	case ValueEnum:
		return d.DefaultEnum
	}
	return nil
}

// OffValueAny returns the value produced when the master kill switch is active (false for BOOL,
// code default for ENUM).
func (d Definition) OffValueAny() any {
	switch d.ValueType {
	case ValueBool:
		return false
	case ValueEnum:
		return d.DefaultEnum
	}
	return nil
}

// ValidateValue reports whether v is a valid value for this flag definition.
func (d Definition) ValidateValue(v any) bool {
	switch d.ValueType {
	case ValueBool:
		_, ok := v.(bool)
		return ok
	case ValueEnum:
		s, ok := v.(string)
		return ok && slices.Contains(d.AllowedValues, s)
	}
	return false
}

// Validate checks every static invariant of a flag definition.
func (d Definition) Validate() error {
	if !IsValidKey(d.Key) {
		return fmt.Errorf("flags: key %q must match ^[a-z][a-z0-9._-]{0,99}$", d.Key)
	}
	if utf8.RuneCountInString(d.Description) > MaxDescriptionLength {
		return fmt.Errorf("flags: %q description exceeds %d characters", d.Key, MaxDescriptionLength)
	}
	if _, ok := ParseLifecycle(string(d.Lifecycle)); !ok {
		return fmt.Errorf("flags: %q has invalid lifecycle %q", d.Key, d.Lifecycle)
	}
	if _, ok := ParseGovernance(string(d.Governance)); !ok {
		return fmt.Errorf("flags: %q has invalid governance %q", d.Key, d.Governance)
	}
	if d.ReviewAfter != "" {
		if _, err := time.Parse(time.DateOnly, d.ReviewAfter); err != nil {
			return fmt.Errorf("flags: %q reviewAfter %q must be YYYY-MM-DD", d.Key, d.ReviewAfter)
		}
	}
	switch d.ValueType {
	case ValueBool:
		if len(d.AllowedValues) > 0 {
			return fmt.Errorf("flags: bool flag %q must not declare allowedValues", d.Key)
		}
	case ValueEnum:
		if len(d.AllowedValues) == 0 {
			return fmt.Errorf("flags: enum flag %q must declare at least one allowed value", d.Key)
		}
		seen := make(map[string]bool, len(d.AllowedValues))
		for _, v := range d.AllowedValues {
			if !IsValidEnumValue(v) {
				return fmt.Errorf("flags: enum flag %q has invalid allowed value %q", d.Key, v)
			}
			if seen[v] {
				return fmt.Errorf("flags: enum flag %q duplicates allowed value %q", d.Key, v)
			}
			seen[v] = true
		}
		if !seen[d.DefaultEnum] {
			return fmt.Errorf("flags: enum flag %q default %q is not in allowedValues", d.Key, d.DefaultEnum)
		}
	default:
		return fmt.Errorf("flags: %q has invalid valueType %q", d.Key, d.ValueType)
	}
	return nil
}

// BoolFlag is a code-declared boolean feature flag.
type BoolFlag struct {
	def Definition
}

// Bool declares a boolean feature flag with key and safe code default. Panics if key is invalid (a
// programming error caught at package init or start-up).
func Bool(key string, defaultValue bool) BoolFlag {
	d := Definition{
		Key:         key,
		ValueType:   ValueBool,
		DefaultBool: defaultValue,
		Lifecycle:   LifecycleRelease,
		Governance:  GovernanceOperatorsOnly,
	}
	if err := d.Validate(); err != nil {
		panic(err)
	}
	return BoolFlag{def: d}
}

// Key returns the flag's key.
func (f BoolFlag) Key() string { return f.def.Key }

// Default returns the code-declared default value.
func (f BoolFlag) Default() bool { return f.def.DefaultBool }

// Definition returns the type-erased metadata for module registration and sync.
func (f BoolFlag) Definition() Definition { return f.def }

// Description sets the human-readable description shown in admin UIs.
func (f BoolFlag) Description(text string) BoolFlag {
	f.def.Description = strings.TrimSpace(text)
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// Lifecycle sets the expected lifecycle of the flag.
func (f BoolFlag) Lifecycle(l Lifecycle) BoolFlag {
	f.def.Lifecycle = l
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// Governance sets who may mutate client overrides (default OperatorsOnly).
func (f BoolFlag) Governance(g Governance) BoolFlag {
	f.def.Governance = g
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// ExposeToClient marks the flag safe to include in server-evaluated client/mobile bootstrap maps.
func (f BoolFlag) ExposeToClient() BoolFlag {
	f.def.ExposeToClient = true
	return f
}

// ReviewAfter sets an ISO-8601 date (YYYY-MM-DD) after which the flag should be reviewed for cleanup.
func (f BoolFlag) ReviewAfter(isoDate string) BoolFlag {
	f.def.ReviewAfter = isoDate
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// EnumFlag is a code-declared closed-enum feature flag whose values are typed string constants T.
type EnumFlag[T ~string] struct {
	def Definition
}

// Enum declares a closed-enum feature flag with key, safe default, and the complete allowed set of
// variants. Panics on invalid key, empty/duplicate/invalid variants, or default outside allowed.
func Enum[T ~string](key string, defaultValue T, allowed ...T) EnumFlag[T] {
	vals := make([]string, len(allowed))
	for i, a := range allowed {
		vals[i] = string(a)
	}
	d := Definition{
		Key:           key,
		ValueType:     ValueEnum,
		AllowedValues: vals,
		DefaultEnum:   string(defaultValue),
		Lifecycle:     LifecycleRelease,
		Governance:    GovernanceOperatorsOnly,
	}
	if err := d.Validate(); err != nil {
		panic(err)
	}
	return EnumFlag[T]{def: d}
}

// Key returns the flag's key.
func (f EnumFlag[T]) Key() string { return f.def.Key }

// Default returns the code-declared default variant.
func (f EnumFlag[T]) Default() T { return T(f.def.DefaultEnum) }

// Allowed returns a copy of the allowed variants.
func (f EnumFlag[T]) Allowed() []T {
	out := make([]T, len(f.def.AllowedValues))
	for i, s := range f.def.AllowedValues {
		out[i] = T(s)
	}
	return out
}

// Definition returns the type-erased metadata for module registration and sync.
func (f EnumFlag[T]) Definition() Definition {
	cp := f.def
	cp.AllowedValues = slices.Clone(f.def.AllowedValues)
	return cp
}

// Description sets the human-readable description shown in admin UIs.
func (f EnumFlag[T]) Description(text string) EnumFlag[T] {
	f.def.Description = strings.TrimSpace(text)
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// Lifecycle sets the expected lifecycle of the flag.
func (f EnumFlag[T]) Lifecycle(l Lifecycle) EnumFlag[T] {
	f.def.Lifecycle = l
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// Governance sets who may mutate client overrides (default OperatorsOnly).
func (f EnumFlag[T]) Governance(g Governance) EnumFlag[T] {
	f.def.Governance = g
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}

// ExposeToClient marks the flag safe to include in server-evaluated client/mobile bootstrap maps.
func (f EnumFlag[T]) ExposeToClient() EnumFlag[T] {
	f.def.ExposeToClient = true
	return f
}

// ReviewAfter sets an ISO-8601 date (YYYY-MM-DD) after which the flag should be reviewed for cleanup.
func (f EnumFlag[T]) ReviewAfter(isoDate string) EnumFlag[T] {
	f.def.ReviewAfter = isoDate
	if err := f.def.Validate(); err != nil {
		panic(err)
	}
	return f
}
