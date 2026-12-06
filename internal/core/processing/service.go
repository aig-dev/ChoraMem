package processing

import (
	"context"
	"errors"

	"github.com/aig-dev/ChoraMem/memoryindex"
	contract "github.com/aig-dev/ChoraMem/processing"
)

type ControlStore interface {
	StageProcessingControl(context.Context, contract.Control) (contract.State, error)
	ReadProcessingControl(context.Context, string) (contract.State, bool, error)
	ConfirmProcessingControl(context.Context, contract.Control) (contract.State, error)
	CheckProcessing(context.Context, string, *contract.Snapshot) error
}

// Qualifier belongs to the source authority, independent of Core's generation
// state. Implementations must freshly verify current content access and never
// treat a declared Source/Grant as permission by itself.
type Qualifier interface {
	Qualify(context.Context, contract.Purpose, contract.Snapshot) error
}

// AttemptQualifier is required for controlled actual sends. A source-only
// qualifier cannot silently authorize an endpoint it has never checked.
type AttemptQualifier interface {
	QualifyAttempt(context.Context, contract.Purpose, contract.Snapshot, string) error
}
type QualifierFunc func(context.Context, contract.Purpose, contract.Snapshot) error

func (f QualifierFunc) Qualify(ctx context.Context, p contract.Purpose, s contract.Snapshot) error {
	return f(ctx, p, s)
}

type Service struct {
	store     ControlStore
	index     memoryindex.Index
	qualifier Qualifier
}

func NewService(store ControlStore, index memoryindex.Index, qualifier Qualifier) *Service {
	return &Service{store: store, index: index, qualifier: qualifier}
}

// Set runs three separate commit boundaries. No local transaction spans the
// external Index RPC; exact-generation confirmation rejects a superseded intent.
// Authentication of the controller is the public transport's responsibility.
func (s *Service) Set(ctx context.Context, intent contract.Control) (contract.State, error) {
	if err := contract.Validate(intent); err != nil {
		return contract.State{}, err
	}
	if s == nil || s.store == nil {
		return contract.State{}, contract.ErrUnavailable
	}
	state, err := s.store.StageProcessingControl(ctx, intent)
	if err != nil {
		return contract.State{}, err
	}
	if state.ControllerRef != intent.ControllerRef {
		return contract.State{}, contract.ErrControlConflict
	}
	if state.Enabled && s.qualifier == nil {
		return state, contract.ErrUnavailable
	}
	if s.index != nil {
		controller, ok := s.index.(memoryindex.ProcessingController)
		if !ok {
			return state, contract.ErrUnavailable
		}
		applied, err := controller.ApplyProcessingControl(ctx, state.Control)
		if err != nil {
			if ctx.Err() != nil {
				return state, ctx.Err()
			}
			return state, contract.ErrUnavailable
		}
		if applied != state.Control {
			return state, contract.ErrControlConflict
		}
	}
	return s.store.ConfirmProcessingControl(ctx, state.Control)
}
func (s *Service) Get(ctx context.Context, ref string) (contract.State, bool, error) {
	if !contract.ValidControllerRef(ref) {
		return contract.State{}, false, contract.ErrInvalidControl
	}
	if s == nil || s.store == nil {
		return contract.State{}, false, contract.ErrUnavailable
	}
	return s.store.ReadProcessingControl(ctx, ref)
}
func (s *Service) Check(ctx context.Context, tenant string, purpose contract.Purpose, input *contract.Snapshot) error {
	return s.check(ctx, tenant, purpose, input, "")
}

// CheckAttempt never falls back to a source-only check. A separate public RPC
// also makes servers predating receiver checks fail closed.
func (s *Service) CheckAttempt(ctx context.Context, tenant string, purpose contract.Purpose, input *contract.Snapshot, origin string) error {
	if !contract.ValidAttemptPurpose(purpose) || !contract.ValidAttemptOrigin(origin) {
		return contract.ErrInvalidSnapshot
	}
	return s.check(ctx, tenant, purpose, input, origin)
}

func (s *Service) check(ctx context.Context, tenant string, purpose contract.Purpose, input *contract.Snapshot, origin string) error {
	if !contract.ValidPurpose(purpose) || !contract.ValidControllerRef(tenant) {
		return contract.ErrInvalidSnapshot
	}
	if s == nil || s.store == nil {
		return contract.ErrUnavailable
	}
	var snapshot *contract.Snapshot
	if input != nil {
		value, err := contract.Normalize(*input)
		if err != nil {
			return err
		}
		if value.RequesterRef != tenant {
			return contract.ErrInvalidSnapshot
		}
		snapshot = &value
	}
	if err := s.store.CheckProcessing(ctx, tenant, snapshot); err != nil {
		return err
	}
	if snapshot != nil {
		if s.qualifier == nil {
			return contract.ErrUnavailable
		}
		var err error
		if origin != "" {
			qualifier, ok := s.qualifier.(AttemptQualifier)
			if !ok {
				return contract.ErrUnavailable
			}
			err = qualifier.QualifyAttempt(ctx, purpose, *snapshot, origin)
		} else {
			err = s.qualifier.Qualify(ctx, purpose, *snapshot)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, contract.ErrDenied) {
				return contract.ErrDenied
			}
			return contract.ErrUnavailable
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A control may have changed while the external source authority was queried.
	return s.store.CheckProcessing(ctx, tenant, snapshot)
}
