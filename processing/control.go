// Package processing owns neutral processing eligibility, not content access.
package processing

import (
	"errors"
	"math"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidControl  = errors.New("invalid processing control")
	ErrControlConflict = errors.New("processing generation conflicts with recorded intent")
	ErrContextRequired = errors.New("controlled processing context required")
)

// Control is an authenticated controller's monotonically ordered intent.
// Internal callers must establish controller authority before staging it.
type Control struct {
	ControllerRef string
	Generation    uint64
	Enabled       bool
}

// State distinguishes a durable intent from a fully applied external barrier.
// Staging alone never advances AppliedGeneration; confirmation follows the Index barrier.
type State struct {
	Control
	AppliedGeneration uint64
}

// ValidControllerRef uses Core's existing cross-adapter identity byte bound.
// Whitespace and controls cannot masquerade as distinct control principals.
func ValidControllerRef(ref string) bool {
	if ref == "" || len(ref) > MaxStableRefBytes || !utf8.ValidString(ref) {
		return false
	}
	for _, value := range ref {
		if unicode.IsSpace(value) || unicode.IsControl(value) {
			return false
		}
	}
	return true
}

func Validate(control Control) error {
	if !ValidControllerRef(control.ControllerRef) || control.Generation == 0 || control.Generation > math.MaxInt64 {
		return ErrInvalidControl
	}
	return nil
}
