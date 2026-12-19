package processing

import (
	"context"
	"errors"
	"maps"
	"slices"

	contract "github.com/aig-dev/ChoraMem/processing"
)

// OptionalInputs lives only for one fresh selection or consolidation. Each entry is indivisible:
// a whole candidate, an evidence episode, or a Worker comparison target.
// A nil value excludes this whole item from reconstruction. Never mutate the
// original admission, or subtract an individual source from a derived item.
type OptionalInputs map[string]*contract.Snapshot

func (items OptionalInputs) Include(key string, snapshot *contract.Snapshot) bool {
	if items == nil || snapshot == nil {
		return true
	} // legacy tenant
	if prior, found := items[key]; found && prior == nil {
		return false
	}
	items[key] = snapshot
	return true
}

// ExcludeDenied is called only after an explicit source denial.
// Controller changes must still invalidate the entire selection. No database
// transaction spans these checks. The caller requalifies the rebuilt closure.
func (items OptionalInputs) ExcludeDenied(ctx context.Context, service *Service, tenant string, purpose contract.Purpose, base, whole *contract.Snapshot) error {
	if base == nil || whole == nil || len(items) == 0 {
		return contract.ErrDenied
	}
	if err := service.store.CheckProcessing(ctx, tenant, whole); err != nil {
		return err
	}
	if err := service.Check(ctx, tenant, purpose, base); err != nil {
		return err
	}
	removed := false
	for _, key := range slices.Sorted(maps.Keys(items)) {
		combined, err := contract.Merge(*base, *items[key])
		if err != nil {
			return err
		}
		err = service.Check(ctx, tenant, purpose, &combined)
		if errors.Is(err, contract.ErrDenied) {
			items[key] = nil
			removed = true
			continue
		}
		if err != nil {
			return err
		}
	}
	if !removed {
		return contract.ErrDenied
	}
	return service.store.CheckProcessing(ctx, tenant, whole)
}
