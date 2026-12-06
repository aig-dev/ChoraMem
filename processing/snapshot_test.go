package processing

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func sample() Snapshot {
	return Snapshot{RequesterRef: "b", Grants: []Grant{{ControllerRef: "b", Generation: 2}, {ControllerRef: "a", Generation: 1}}, Sources: []Source{{ControllerRef: "a", SourceRef: "asset:exact-version"}, {ControllerRef: "b", SourceRef: "input:one"}}}
}

func TestSnapshotCanonicalizesWithoutChangingCaller(t *testing.T) {
	input := sample()
	input.Sources = append(input.Sources, input.Sources[0])
	input.Grants = append(input.Grants, input.Grants[0])
	got, err := Normalize(input)
	if err != nil {
		t.Fatal(err)
	}
	want := Snapshot{RequesterRef: "b", Grants: []Grant{{ControllerRef: "a", Generation: 1}, {ControllerRef: "b", Generation: 2}}, Sources: []Source{{ControllerRef: "a", SourceRef: "asset:exact-version"}, {ControllerRef: "b", SourceRef: "input:one"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("canonical=%+v", got)
	}
	got.Grants[0].Generation = 99
	got.Sources[0].SourceRef = "changed"
	if input.Grants[1].Generation != 1 || input.Sources[0].SourceRef != "asset:exact-version" {
		t.Fatal("normalization aliases mutable caller data")
	}
}
func TestSnapshotRejectsIncompleteOrConflictingAuthority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Snapshot)
	}{
		{"missing requester", func(s *Snapshot) { s.RequesterRef = "" }},
		{"missing requester grant", func(s *Snapshot) { s.Grants = s.Grants[1:] }},
		{"missing source grant", func(s *Snapshot) { s.Grants = s.Grants[:1] }},
		{"no source anchors", func(s *Snapshot) { s.Sources = nil }},
		{"invalid controller", func(s *Snapshot) { s.Grants[0].ControllerRef = "b\n" }},
		{"invalid source", func(s *Snapshot) { s.Sources[0].SourceRef = "\xff" }},
		{"zero generation", func(s *Snapshot) { s.Grants[0].Generation = 0 }},
		{"generation overflow", func(s *Snapshot) { s.Grants[0].Generation = math.MaxInt64 + 1 }},
		{"conflicting generation", func(s *Snapshot) { s.Grants = append(s.Grants, Grant{ControllerRef: "a", Generation: 2}) }},
		{"oversized reference", func(s *Snapshot) { s.Sources[0].SourceRef = strings.Repeat("界", 129) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sample()
			tc.change(&s)
			if _, err := Normalize(s); !errors.Is(err, ErrInvalidSnapshot) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}
func TestSnapshotCannotMergeAcrossRequesterOrGeneration(t *testing.T) {
	a := sample()
	b := sample()
	b.Sources = append(b.Sources, Source{ControllerRef: "a", SourceRef: "second"})
	got, err := Merge(a, b)
	if err != nil || len(got.Sources) != 3 {
		t.Fatalf("merge=%+v %v", got, err)
	}
	b.Grants[0].Generation = 3
	if _, err := Merge(a, b); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("mixed-generation work accepted: %v", err)
	}
	b = sample()
	b.RequesterRef = "a"
	if _, err := Merge(a, b); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("mixed requester accepted: %v", err)
	}
}
func TestSnapshotBudgetRejectsWholeDependencySet(t *testing.T) {
	s := sample()
	for i := 0; i < 220; i++ {
		s.Sources = append(s.Sources, Source{ControllerRef: "a", SourceRef: strings.Repeat("x", 380) + string(rune('一'+i))})
	}
	if _, err := Normalize(s); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("oversized context accepted: %v", err)
	}
}
