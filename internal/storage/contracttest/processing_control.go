package contracttest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/storage"
)

type processingControlStore interface {
	StageProcessingControl(context.Context, processing.Control) (processing.State, error)
	ReadProcessingControl(context.Context, string) (processing.State, bool, error)
}

func requireProcessingControl(t *testing.T, store storage.CoreStore) processingControlStore {
	t.Helper()
	controls, ok := store.(processingControlStore)
	if !ok {
		t.Fatal("Core Store does not implement durable processing control")
	}
	return controls
}

// RunProcessingControl verifies the same state machine against both real databases.
func RunProcessingControl(t *testing.T, factory Factory) {
	t.Helper()
	t.Run("processing_control_lifecycle", func(t *testing.T) {
		store := migratedStore(t, factory)
		controls := requireProcessingControl(t, store)
		ctx := testContext(t)
		if state, found, err := controls.ReadProcessingControl(ctx, "owner"); err != nil || found || state != (processing.State{}) {
			t.Fatalf("fresh controller: (%#v, %v, %v)", state, found, err)
		}
		for _, input := range []processing.Control{
			{ControllerRef: "owner", Generation: 1, Enabled: true},
			{ControllerRef: "owner", Generation: 1, Enabled: true},
			{ControllerRef: "owner", Generation: 3, Enabled: false},
			{ControllerRef: "owner", Generation: 2, Enabled: true},
			{ControllerRef: "owner", Generation: 1, Enabled: false},
		} {
			state, err := controls.StageProcessingControl(ctx, input)
			want := processing.State{Control: input}
			if input.Generation == 2 || (input.Generation == 1 && !input.Enabled) {
				want = processing.State{Control: processing.Control{ControllerRef: "owner", Generation: 3}}
			}
			if err != nil || state != want {
				t.Fatalf("stage %#v: got (%#v, %v), want %#v", input, state, err, want)
			}
		}
		if _, err := controls.StageProcessingControl(ctx, processing.Control{ControllerRef: "owner", Generation: 3, Enabled: true}); !errors.Is(err, processing.ErrControlConflict) {
			t.Fatalf("same generation different intent: %v", err)
		}
		want := processing.State{Control: processing.Control{ControllerRef: "owner", Generation: 7, Enabled: true}}
		if got, err := controls.StageProcessingControl(ctx, want.Control); err != nil || got != want {
			t.Fatalf("regrant: %#v, %v", got, err)
		}
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if got, found, err := controls.ReadProcessingControl(ctx, "owner"); err != nil || !found || got != want {
			t.Fatalf("repeated migration lost control: %#v, %v, %v", got, found, err)
		}
		if _, found, err := controls.ReadProcessingControl(ctx, "unregistered"); err != nil || found {
			t.Fatalf("unrelated controller changed: %v, %v", found, err)
		}
	})
	t.Run("processing_control_rejects_invalid_without_writes", func(t *testing.T) {
		store := migratedStore(t, factory)
		controls := requireProcessingControl(t, store)
		ctx := testContext(t)
		valid := processing.Control{ControllerRef: "owner", Generation: 1, Enabled: true}
		for _, ref := range []string{"", " owner", "owner ", "a b", "a\nb", "a\x00b", string([]byte{0xff}), strings.Repeat("x", 385)} {
			input := valid
			input.ControllerRef = ref
			if _, err := controls.StageProcessingControl(ctx, input); !errors.Is(err, processing.ErrInvalidControl) {
				t.Fatalf("invalid ref %q: %v", ref, err)
			}
			if _, _, err := controls.ReadProcessingControl(ctx, ref); !errors.Is(err, processing.ErrInvalidControl) {
				t.Fatalf("invalid read ref %q: %v", ref, err)
			}
		}
		for _, generation := range []uint64{0, uint64(math.MaxInt64) + 1, math.MaxUint64} {
			input := valid
			input.Generation = generation
			if _, err := controls.StageProcessingControl(ctx, input); !errors.Is(err, processing.ErrInvalidControl) {
				t.Fatalf("invalid generation %d: %v", generation, err)
			}
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := controls.StageProcessingControl(canceled, valid); err == nil {
			t.Fatal("canceled stage succeeded")
		}
		if _, found, err := controls.ReadProcessingControl(ctx, "owner"); err != nil || found {
			t.Fatalf("invalid or canceled stage wrote control: %v, %v", found, err)
		}
		valid.Generation = math.MaxInt64
		if got, err := controls.StageProcessingControl(ctx, valid); err != nil || got.Control != valid || got.AppliedGeneration != 0 {
			t.Fatalf("max generation: %#v, %v", got, err)
		}
	})
	t.Run("processing_control_references_are_byte_exact", func(t *testing.T) {
		controls := requireProcessingControl(t, migratedStore(t, factory))
		ctx := testContext(t)
		refs := []string{"Owner", "owner", "é", "é", "用户", strings.Repeat("x", 384)}
		for i, ref := range refs {
			input := processing.Control{ControllerRef: ref, Generation: uint64(i + 1), Enabled: i%2 == 0}
			if _, err := controls.StageProcessingControl(ctx, input); err != nil {
				t.Fatalf("stage %q: %v", ref, err)
			}
		}
		for i, ref := range refs {
			got, found, err := controls.ReadProcessingControl(ctx, ref)
			want := processing.Control{ControllerRef: ref, Generation: uint64(i + 1), Enabled: i%2 == 0}
			if err != nil || !found || got.Control != want || got.AppliedGeneration != 0 {
				t.Fatalf("read %q: %#v, %v, %v", ref, got, found, err)
			}
		}
	})
	t.Run("processing_control_concurrent_monotonicity", func(t *testing.T) {
		controls := requireProcessingControl(t, migratedStore(t, factory))
		ctx := testContext(t)
		const count = 24
		start := make(chan struct{})
		results := make(chan error, count)
		var group sync.WaitGroup
		for i := 1; i <= count; i++ {
			group.Add(1)
			go func(g uint64) {
				defer group.Done()
				<-start
				state, err := controls.StageProcessingControl(ctx, processing.Control{ControllerRef: "owner", Generation: g, Enabled: g%2 == 0})
				if err == nil && (state.Generation < g || state.AppliedGeneration != 0) {
					err = fmt.Errorf("regressed or applied state: %#v", state)
				}
				results <- err
			}(uint64(i))
		}
		close(start)
		group.Wait()
		close(results)
		for err := range results {
			if err != nil {
				t.Fatal(err)
			}
		}
		state, found, err := controls.ReadProcessingControl(ctx, "owner")
		if err != nil || !found || state.Generation != count || !state.Enabled || state.AppliedGeneration != 0 {
			t.Fatalf("final state: %#v, %v, %v", state, found, err)
		}
	})
	t.Run("processing_control_same_generation_one_winner", func(t *testing.T) {
		controls := requireProcessingControl(t, migratedStore(t, factory))
		ctx := testContext(t)
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, enabled := range []bool{false, true} {
			go func(enabled bool) {
				<-start
				_, err := controls.StageProcessingControl(ctx, processing.Control{ControllerRef: "owner", Generation: 1, Enabled: enabled})
				results <- err
			}(enabled)
		}
		close(start)
		successes, conflicts := 0, 0
		for i := 0; i < 2; i++ {
			err := <-results
			if err == nil {
				successes++
			} else if errors.Is(err, processing.ErrControlConflict) {
				conflicts++
			} else {
				t.Fatal(err)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
		}
	})
	t.Run("processing_control_independent_enrollments", func(t *testing.T) {
		controls := requireProcessingControl(t, migratedStore(t, factory))
		ctx := testContext(t)
		start := make(chan struct{})
		results := make(chan error, 24)
		for n := 0; n < 24; n++ {
			go func(n int) {
				<-start
				_, err := controls.StageProcessingControl(ctx, processing.Control{ControllerRef: fmt.Sprintf("independent-%d", n), Generation: 1})
				results <- err
			}(n)
		}
		close(start)
		for n := 0; n < 24; n++ {
			if err := <-results; err != nil {
				t.Errorf("independent enrollment failed: %v", err)
			}
		}
	})

}
