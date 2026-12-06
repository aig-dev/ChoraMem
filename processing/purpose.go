package processing

// Purpose names a fixed Core execution boundary, never a caller-defined bypass.
type Purpose string

const (
	PurposeSourceAdmission Purpose = "memory.source.admit"
	PurposeIndexSearch     Purpose = "memory.index.search"
	PurposeIndexUpsert     Purpose = "memory.index.upsert"
	PurposeConsolidation   Purpose = "memory.consolidation"
	PurposeSelection       Purpose = "memory.select"
)

func ValidPurpose(purpose Purpose) bool {
	switch purpose {
	case PurposeSourceAdmission, PurposeIndexSearch, PurposeIndexUpsert, PurposeConsolidation, PurposeSelection:
		return true
	default:
		return false
	}
}
