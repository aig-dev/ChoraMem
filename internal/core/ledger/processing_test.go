package ledger

import (
	"errors"
	"github.com/aig-dev/ChoraMem/processing"
	"testing"
)

func processingSource() SourceEvent {
	event := source("qualified-source")
	event.Provenance = []processing.Source{{ControllerRef: "source-owner", SourceRef: "physical:one"}}
	event.Processing = &processing.Snapshot{RequesterRef: event.Scope.TenantRef, Grants: []processing.Grant{{ControllerRef: event.Scope.TenantRef, Generation: 1}, {ControllerRef: "source-owner", Generation: 2}}, Sources: append([]processing.Source(nil), event.Provenance...)}
	return event
}
func TestSourceProvenanceAndFirstAdmissionCannotBeRewritten(t *testing.T) {
	l := New()
	original := processingSource()
	if _, _, err := l.Observe(original, EpisodeBinding{}); err != nil {
		t.Fatal(err)
	}
	original.Provenance[0].SourceRef = "caller-mutated"
	original.Processing.Grants[0].Generation = 99
	original.Processing.Sources[0].SourceRef = "caller-mutated"
	if _, _, err := l.Observe(processingSource(), binding(RoleSituation)); err != nil {
		t.Fatalf("caller mutation changed stored source: %v", err)
	}
	for _, change := range []func(*SourceEvent){
		func(e *SourceEvent) { e.Processing.Grants[0].Generation++ },
		func(e *SourceEvent) {
			e.Provenance[0].SourceRef = "renamed"
			e.Processing.Sources[0].SourceRef = "renamed"
		},
		func(e *SourceEvent) { e.Processing = nil },
	} {
		event := processingSource()
		change(&event)
		if _, _, err := l.Observe(event, EpisodeBinding{}); !errors.Is(err, ErrSourceEventConflict) {
			t.Fatalf("changed metadata accepted: %v", err)
		}
	}
}
func TestOrdinarySourceCannotAcquireRetroactiveProcessingAdmission(t *testing.T) {
	l := New()
	ordinary := processingSource()
	ordinary.Processing = nil
	if _, _, err := l.Observe(ordinary, EpisodeBinding{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Observe(processingSource(), binding(RoleSituation)); !errors.Is(err, ErrSourceEventConflict) {
		t.Fatalf("old raw source re-admitted: %v", err)
	}
	if _, _, err := l.Observe(ordinary, binding(RoleSituation)); err != nil {
		t.Fatalf("ordinary fact relation rejected: %v", err)
	}
}
func TestSourceAdmissionMustMatchExactTenantAndImmutableProvenance(t *testing.T) {
	for name, change := range map[string]func(*SourceEvent){
		"wrong requester":      func(e *SourceEvent) { e.Processing.RequesterRef = "someone-else" },
		"missing provenance":   func(e *SourceEvent) { e.Provenance = nil },
		"missing source grant": func(e *SourceEvent) { e.Processing.Grants = e.Processing.Grants[:1] },
		"different source":     func(e *SourceEvent) { e.Processing.Sources[0].SourceRef = "someone-else:content" },
		"invalid controller":   func(e *SourceEvent) { e.Provenance[0].ControllerRef = "bad owner" },
	} {
		t.Run(name, func(t *testing.T) {
			event := processingSource()
			change(&event)
			if err := Validate(event, EpisodeBinding{}); !errors.Is(err, ErrInvalidSourceEvent) {
				t.Fatalf("invalid metadata: %v", err)
			}
		})
	}
}
func TestSourceCanonicalizationDoesNotChangeProvenanceOrGrantIdentity(t *testing.T) {
	l := New()
	input := processingSource()
	input.Provenance = append(input.Provenance, input.Provenance[0])
	input.Processing.Sources = append(input.Processing.Sources, input.Processing.Sources[0])
	input.Processing.Grants[0], input.Processing.Grants[1] = input.Processing.Grants[1], input.Processing.Grants[0]
	if _, _, err := l.Observe(input, EpisodeBinding{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Observe(processingSource(), binding(RoleSituation)); err != nil {
		t.Fatalf("same set became conflicting provenance: %v", err)
	}
}
