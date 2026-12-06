package contracttest

import (
	"context"
	"errors"
	"testing"

	"github.com/aig-dev/ChoraMem/processing"
)

type qualifiedControlStore interface {
	processingControlStore
	ConfirmProcessingControl(context.Context, processing.Control) (processing.State, error)
	CheckProcessing(context.Context, string, *processing.Snapshot) error
}

func RunProcessingQualification(t *testing.T, factory Factory) {
	t.Helper()
	t.Run("pending_confirmation_revocation_and_regrant", func(t *testing.T) {
		store := migratedStore(t, factory)
		controls, ok := store.(qualifiedControlStore)
		if !ok {
			t.Fatal("Core Store lacks exact confirmation and current snapshot qualification")
		}
		ctx := testContext(t)
		snapshot := processing.Snapshot{RequesterRef: "owner", Grants: []processing.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []processing.Source{{ControllerRef: "owner", SourceRef: "input:one"}}}
		if err := controls.CheckProcessing(ctx, "owner", nil); err != nil {
			t.Fatalf("independent legacy: %v", err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("missing control: %v", err)
		}
		first := processing.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
		if _, err := controls.ConfirmProcessingControl(ctx, first); !errors.Is(err, processing.ErrControlConflict) {
			t.Fatalf("confirmed unstaged intent: %v", err)
		}
		if _, err := controls.StageProcessingControl(ctx, first); err != nil {
			t.Fatal(err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("pending state allowed: %v", err)
		}
		if err := controls.CheckProcessing(ctx, "owner", nil); !errors.Is(err, processing.ErrContextRequired) {
			t.Fatalf("enrolled legacy allowed: %v", err)
		}
		if state, err := controls.ConfirmProcessingControl(ctx, first); err != nil || state.AppliedGeneration != 1 {
			t.Fatalf("confirm=%+v %v", state, err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); err != nil {
			t.Fatalf("valid snapshot: %v", err)
		}
		revoked := processing.Control{ControllerRef: "owner", Generation: 2, Enabled: false}
		if _, err := controls.StageProcessingControl(ctx, revoked); err != nil {
			t.Fatal(err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("staged revoke still allows: %v", err)
		}
		if state, err := controls.ConfirmProcessingControl(ctx, first); err != nil || state.Generation != 2 || state.AppliedGeneration != 1 {
			t.Fatalf("late confirmation changed current: %+v %v", state, err)
		}
		if _, err := controls.ConfirmProcessingControl(ctx, revoked); err != nil {
			t.Fatal(err)
		}
		snapshot.Grants[0].Generation = 2
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("disabled generation allowed: %v", err)
		}
		regrant := processing.Control{ControllerRef: "owner", Generation: 3, Enabled: true}
		if _, err := controls.StageProcessingControl(ctx, regrant); err != nil {
			t.Fatal(err)
		}
		if _, err := controls.ConfirmProcessingControl(ctx, regrant); err != nil {
			t.Fatal(err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("old work revived: %v", err)
		}
		snapshot.Grants[0].Generation = 3
		if err := controls.CheckProcessing(ctx, "owner", &snapshot); err != nil {
			t.Fatalf("new work denied: %v", err)
		}
		if err := controls.CheckProcessing(ctx, "someone-else", &snapshot); !errors.Is(err, processing.ErrInvalidSnapshot) {
			t.Fatalf("scope mismatch: %v", err)
		}
	})
	t.Run("all_source_controllers_must_be_confirmed_and_current", func(t *testing.T) {
		store := migratedStore(t, factory)
		controls, ok := store.(qualifiedControlStore)
		if !ok {
			t.Fatal("missing processing qualification")
		}
		ctx := testContext(t)
		owner := processing.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
		source := processing.Control{ControllerRef: "source", Generation: 1, Enabled: true}
		for _, c := range []processing.Control{owner, source} {
			if _, err := controls.StageProcessingControl(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := controls.ConfirmProcessingControl(ctx, owner); err != nil {
			t.Fatal(err)
		}
		input := processing.Snapshot{RequesterRef: "owner", Grants: []processing.Grant{{ControllerRef: "owner", Generation: 1}, {ControllerRef: "source", Generation: 1}}, Sources: []processing.Source{{ControllerRef: "source", SourceRef: "asset:version"}}}
		if err := controls.CheckProcessing(ctx, "owner", &input); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("pending source allowed: %v", err)
		}
		if _, err := controls.ConfirmProcessingControl(ctx, source); err != nil {
			t.Fatal(err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &input); err != nil {
			t.Fatal(err)
		}
		source.Generation = 2
		source.Enabled = false
		if _, err := controls.StageProcessingControl(ctx, source); err != nil {
			t.Fatal(err)
		}
		if err := controls.CheckProcessing(ctx, "owner", &input); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("source revoke ignored: %v", err)
		}
		current, _, err := controls.ReadProcessingControl(ctx, "owner")
		if err != nil || !current.Enabled || current.Generation != 1 {
			t.Fatalf("other controller changed requester: %+v %v", current, err)
		}
	})
	t.Run("failed_confirmation_does_not_mark_applied", func(t *testing.T) {
		store := migratedStore(t, factory)
		controls, ok := store.(qualifiedControlStore)
		if !ok {
			t.Fatal("missing processing qualification")
		}
		ctx := testContext(t)
		intent := processing.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
		if _, err := controls.StageProcessingControl(ctx, intent); err != nil {
			t.Fatal(err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := controls.ConfirmProcessingControl(canceled, intent); err == nil {
			t.Fatal("canceled confirmation succeeded")
		}
		conflict := intent
		conflict.Enabled = false
		if _, err := controls.ConfirmProcessingControl(ctx, conflict); !errors.Is(err, processing.ErrControlConflict) {
			t.Fatalf("conflicting confirmation: %v", err)
		}
		current, _, err := controls.ReadProcessingControl(ctx, "owner")
		if err != nil || current.AppliedGeneration != 0 {
			t.Fatalf("false applied: %+v %v", current, err)
		}
	})
}
