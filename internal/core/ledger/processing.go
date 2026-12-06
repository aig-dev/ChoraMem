package ledger

import (
	"fmt"
	"github.com/aig-dev/ChoraMem/processing"
	"slices"
)

// NormalizeSource validates and owns both immutable provenance and the first
// processing admission. A later relation cannot retrofit, remove or refresh it.
// Current permission is checked by the authoritative Store, not this pure ledger.
func NormalizeSource(event SourceEvent) (SourceEvent, error) {
	if err := validateSourceEvent(event); err != nil {
		return SourceEvent{}, err
	}
	sources, err := processing.NormalizeSources(event.Provenance)
	if err != nil {
		return SourceEvent{}, fmt.Errorf("%w: invalid processing provenance", ErrInvalidSourceEvent)
	}
	event.Provenance = sources
	if event.Processing != nil {
		snapshot, err := processing.Normalize(*event.Processing)
		if err != nil || snapshot.RequesterRef != event.Scope.TenantRef || !slices.Equal(snapshot.Sources, sources) {
			return SourceEvent{}, fmt.Errorf("%w: admission must match source provenance and tenant", ErrInvalidSourceEvent)
		}
		event.Processing = &snapshot
	}
	return event, nil
}

// SameSource compares canonical immutable inputs, including first admission.
func SameSource(left, right SourceEvent) bool {
	return left.Ref == right.Ref && left.Scope == right.Scope && left.ActorKind == right.ActorKind && left.ActorRef == right.ActorRef && left.Text == right.Text && left.Constitution == right.Constitution && slices.Equal(left.Provenance, right.Provenance) && processing.EqualSnapshots(left.Processing, right.Processing)
}
