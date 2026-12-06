package processing

import processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"

// ToProto validates and copies permission metadata outside model-visible text.
// Nil is the explicit legacy-unregistered mode, never an enabled grant.
func ToProto(snapshot *Snapshot) (*processingv1.Snapshot, error) {
	if snapshot == nil {
		return nil, nil
	}
	value, err := Normalize(*snapshot)
	if err != nil {
		return nil, err
	}
	out := &processingv1.Snapshot{RequesterRef: value.RequesterRef}
	for _, g := range value.Grants {
		out.Grants = append(out.Grants, &processingv1.Grant{ControllerRef: g.ControllerRef, Generation: g.Generation})
	}
	for _, s := range value.Sources {
		out.Sources = append(out.Sources, &processingv1.Source{ControllerRef: s.ControllerRef, SourceRef: s.SourceRef})
	}
	return out, nil
}
func FromProto(value *processingv1.Snapshot) (*Snapshot, error) {
	if value == nil {
		return nil, nil
	}
	input := Snapshot{RequesterRef: value.GetRequesterRef()}
	for _, g := range value.GetGrants() {
		input.Grants = append(input.Grants, Grant{ControllerRef: g.GetControllerRef(), Generation: g.GetGeneration()})
	}
	for _, s := range value.GetSources() {
		input.Sources = append(input.Sources, Source{ControllerRef: s.GetControllerRef(), SourceRef: s.GetSourceRef()})
	}
	result, err := Normalize(input)
	if err != nil {
		return nil, err
	}
	return &result, nil
}
