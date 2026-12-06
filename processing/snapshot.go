package processing

import (
	"errors"
	"sort"
	"unicode/utf8"
)

// MaxStableRefBytes is the identity limit shared by both Core adapters.
const MaxStableRefBytes = 384

// MaxSnapshotBytes bounds permission metadata without silently dropping a source.
// It counts UTF-8 identity bytes plus eight bytes per generation, before deduplication.
const MaxSnapshotBytes = 64 * 1024

var ErrInvalidSnapshot = errors.New("invalid processing snapshot")
var ErrUnavailable = errors.New("processing authority is unavailable")
var ErrDenied = errors.New("processing is not currently permitted")

// Source is immutable provenance, not a content-access capability. The authority
// owning SourceRef must independently check current readability and ownership.
type Source struct {
	ControllerRef string `json:"controller_ref"`
	SourceRef     string `json:"source_ref"`
}

// Grant freezes one controller's generation for this operation, including retries.
type Grant struct {
	ControllerRef string `json:"controller_ref"`
	Generation    uint64 `json:"generation"`
}

// Snapshot keeps source identity separate from this operation's authorization.
// Reusing a completed result requires a new snapshot of its immutable sources;
// retrying interrupted work must use its original snapshot.
type Snapshot struct {
	RequesterRef string   `json:"requester_ref"`
	Grants       []Grant  `json:"grants"`
	Sources      []Source `json:"sources"`
}

// Normalize returns an owned, deterministic representation. Missing or
// conflicting dependencies reject the whole operation; none are truncated.
func Normalize(input Snapshot) (Snapshot, error) {
	if !ValidControllerRef(input.RequesterRef) || len(input.Grants) == 0 || len(input.Sources) == 0 {
		return Snapshot{}, ErrInvalidSnapshot
	}
	budget := len(input.RequesterRef)
	grants := make(map[string]uint64)
	for _, g := range input.Grants {
		if Validate(Control{ControllerRef: g.ControllerRef, Generation: g.Generation}) != nil {
			return Snapshot{}, ErrInvalidSnapshot
		}
		budget += len(g.ControllerRef) + 8
		if budget > MaxSnapshotBytes {
			return Snapshot{}, ErrInvalidSnapshot
		}
		if gen, ok := grants[g.ControllerRef]; ok && gen != g.Generation {
			return Snapshot{}, ErrInvalidSnapshot
		}
		grants[g.ControllerRef] = g.Generation
	}
	if _, ok := grants[input.RequesterRef]; !ok {
		return Snapshot{}, ErrInvalidSnapshot
	}
	sources := make(map[Source]struct{})
	for _, s := range input.Sources {
		if !ValidControllerRef(s.ControllerRef) || s.SourceRef == "" || len(s.SourceRef) > MaxStableRefBytes || !utf8.ValidString(s.SourceRef) {
			return Snapshot{}, ErrInvalidSnapshot
		}
		if _, ok := grants[s.ControllerRef]; !ok {
			return Snapshot{}, ErrInvalidSnapshot
		}
		budget += len(s.ControllerRef) + len(s.SourceRef)
		if budget > MaxSnapshotBytes {
			return Snapshot{}, ErrInvalidSnapshot
		}
		sources[s] = struct{}{}
	}
	out := Snapshot{RequesterRef: input.RequesterRef, Grants: make([]Grant, 0, len(grants)), Sources: make([]Source, 0, len(sources))}
	for ref, gen := range grants {
		out.Grants = append(out.Grants, Grant{ControllerRef: ref, Generation: gen})
	}
	for s := range sources {
		out.Sources = append(out.Sources, s)
	}
	sort.Slice(out.Grants, func(i, j int) bool { return out.Grants[i].ControllerRef < out.Grants[j].ControllerRef })
	sort.Slice(out.Sources, func(i, j int) bool {
		a, b := out.Sources[i], out.Sources[j]
		return a.ControllerRef < b.ControllerRef || a.ControllerRef == b.ControllerRef && a.SourceRef < b.SourceRef
	})
	return out, nil
}

// Merge combines inputs of the same operation. It never refreshes a generation.
func Merge(left, right Snapshot) (Snapshot, error) {
	if left.RequesterRef != right.RequesterRef {
		return Snapshot{}, ErrInvalidSnapshot
	}
	if _, err := Normalize(left); err != nil {
		return Snapshot{}, err
	}
	if _, err := Normalize(right); err != nil {
		return Snapshot{}, err
	}
	combined := Snapshot{RequesterRef: left.RequesterRef}
	combined.Grants = append(append([]Grant{}, left.Grants...), right.Grants...)
	combined.Sources = append(append([]Source{}, left.Sources...), right.Sources...)
	return Normalize(combined)
}
