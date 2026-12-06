package processing

import (
	"context"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
)

// GuardLegacySearch checks every semantic query, including secondary lanes.
// It is a local enrollment gate, not an Index-side publication barrier.
func GuardLegacySearch(index memoryindex.Index, admit func(context.Context, string) error) memoryindex.Index {
	if index == nil {
		return nil
	}
	return &legacySearch{Index: index, admit: admit}
}

type legacySearch struct {
	memoryindex.Index
	admit func(context.Context, string) error
}

func (index *legacySearch) Search(ctx context.Context, query memoryindex.Query) ([]memoryindex.Candidate, error) {
	if index.admit == nil {
		return nil, processing.ErrContextRequired
	}
	if err := index.admit(ctx, query.Scope.TenantRef); err != nil {
		return nil, err
	}
	return index.Index.Search(ctx, query)
}
