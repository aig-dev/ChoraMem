package processing

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/aig-dev/ChoraMem/memoryindex"
	contract "github.com/aig-dev/ChoraMem/processing"
)

type controlFixture struct {
	mu    sync.Mutex
	state contract.State
}

func (s *controlFixture) StageProcessingControl(_ context.Context, c contract.Control) (contract.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Generation > s.state.Generation {
		s.state.Control = c
	}
	return s.state, nil
}
func (s *controlFixture) ReadProcessingControl(context.Context, string) (contract.State, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.state.Generation > 0, nil
}
func (s *controlFixture) ConfirmProcessingControl(_ context.Context, c contract.Control) (contract.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Control == c {
		s.state.AppliedGeneration = c.Generation
	}
	return s.state, nil
}
func (s *controlFixture) CheckProcessing(_ context.Context, _ string, snapshot *contract.Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if snapshot == nil && s.state.Generation == 0 {
		return nil
	}
	if snapshot == nil || !s.state.Enabled || s.state.Generation != s.state.AppliedGeneration || s.state.Generation != snapshot.Grants[0].Generation {
		return contract.ErrDenied
	}
	return nil
}

type barrierFixture struct {
	memoryindex.Index
	apply func(context.Context, contract.Control) (contract.Control, error)
}

func (b *barrierFixture) ApplyProcessingControl(ctx context.Context, c contract.Control) (contract.Control, error) {
	return b.apply(ctx, c)
}
func fixtureSnapshot() *contract.Snapshot {
	return &contract.Snapshot{RequesterRef: "owner", Grants: []contract.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []contract.Source{{ControllerRef: "owner", SourceRef: "input"}}}
}
func allow(context.Context, contract.Purpose, contract.Snapshot) error { return nil }

func TestControlDoesNotConfirmWhenIndexBarrierFails(t *testing.T) {
	store := &controlFixture{}
	index := &barrierFixture{apply: func(context.Context, contract.Control) (contract.Control, error) {
		return contract.Control{}, errors.New("private network failure")
	}}
	service := NewService(store, index, QualifierFunc(allow))
	intent := contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
	state, err := service.Set(context.Background(), intent)
	if !errors.Is(err, contract.ErrUnavailable) || state.Control != intent || state.AppliedGeneration != 0 {
		t.Fatalf("false applied: %+v %v", state, err)
	}
	index.apply = func(_ context.Context, c contract.Control) (contract.Control, error) { return c, nil }
	state, err = service.Set(context.Background(), intent)
	if err != nil || state.AppliedGeneration != 1 {
		t.Fatalf("same-intent recovery: %+v %v", state, err)
	}
}
func TestControlCannotConfirmAnIndexAcknowledgmentForAnotherIntent(t *testing.T) {
	store := &controlFixture{}
	index := &barrierFixture{apply: func(_ context.Context, c contract.Control) (contract.Control, error) { c.Generation++; return c, nil }}
	service := NewService(store, index, QualifierFunc(allow))
	state, err := service.Set(context.Background(), contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true})
	if err == nil || state.AppliedGeneration != 0 {
		t.Fatalf("wrong barrier confirmed: %+v %v", state, err)
	}
}
func TestQualificationRechecksAfterExternalAuthorityAndNeverCachesSuccess(t *testing.T) {
	store := &controlFixture{state: contract.State{Control: contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true}, AppliedGeneration: 1}}
	calls := 0
	service := NewService(store, nil, QualifierFunc(func(ctx context.Context, p contract.Purpose, s contract.Snapshot) error {
		calls++
		if p != contract.PurposeIndexUpsert || s.RequesterRef != "owner" || len(s.Sources) != 1 {
			t.Fatal("lost scope or sources")
		}
		if calls == 2 {
			_, err := store.StageProcessingControl(ctx, contract.Control{ControllerRef: "owner", Generation: 2, Enabled: false})
			return err
		}
		return nil
	}))
	if err := service.Check(context.Background(), "owner", contract.PurposeIndexUpsert, fixtureSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := service.Check(context.Background(), "owner", contract.PurposeIndexUpsert, fixtureSnapshot()); !errors.Is(err, contract.ErrDenied) {
		t.Fatalf("late eligibility accepted: %v", err)
	}
	if calls != 2 {
		t.Fatalf("cached positive: %d", calls)
	}
}
func TestMissingAuthorityCannotEnableButRevocationCanFinish(t *testing.T) {
	service := NewService(&controlFixture{}, nil, nil)
	state, err := service.Set(context.Background(), contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true})
	if !errors.Is(err, contract.ErrUnavailable) || state.AppliedGeneration != 0 {
		t.Fatalf("missing authority enabled: %+v %v", state, err)
	}
	state, err = service.Set(context.Background(), contract.Control{ControllerRef: "owner", Generation: 2, Enabled: false})
	if err != nil || state.AppliedGeneration != 2 || state.Enabled {
		t.Fatalf("revoke needs model authority: %+v %v", state, err)
	}
}
