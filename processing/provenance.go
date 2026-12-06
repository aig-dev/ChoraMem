package processing

import (
	"slices"
	"sort"
	"unicode/utf8"
)

// NormalizeSources copies immutable provenance independently of an operation's
// grants. Empty provenance is useful only for unqualified ordinary/legacy facts;
// Normalize still requires sources for any processing Snapshot.
func NormalizeSources(input []Source) ([]Source, error) {
	if len(input) == 0 {
		return nil, nil
	}
	size := 0
	seen := make(map[Source]struct{})
	for _, source := range input {
		if !ValidControllerRef(source.ControllerRef) || source.SourceRef == "" || len(source.SourceRef) > MaxStableRefBytes || !utf8.ValidString(source.SourceRef) {
			return nil, ErrInvalidSnapshot
		}
		size += len(source.ControllerRef) + len(source.SourceRef)
		if size > MaxSnapshotBytes {
			return nil, ErrInvalidSnapshot
		}
		seen[source] = struct{}{}
	}
	result := make([]Source, 0, len(seen))
	for source := range seen {
		result = append(result, source)
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		return a.ControllerRef < b.ControllerRef || a.ControllerRef == b.ControllerRef && a.SourceRef < b.SourceRef
	})
	return result, nil
}

// EqualSnapshots compares semantic metadata, never caller pointer identity.
func EqualSnapshots(a, b *Snapshot) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	left, err := Normalize(*a)
	if err != nil {
		return false
	}
	right, err := Normalize(*b)
	if err != nil {
		return false
	}
	return left.RequesterRef == right.RequesterRef && slices.Equal(left.Grants, right.Grants) && slices.Equal(left.Sources, right.Sources)
}
