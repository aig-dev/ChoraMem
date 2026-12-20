package storage

// TenantDataTables returns only content-owned tables, child before parent.
// processing_controls retains the authorization barrier across restarts.
func TenantDataTables() []string {
	return []string{
		"memory_delivery_receipts",
		"memory_context_episode_evidence",
		"memory_context_items",
		"memory_contexts",
		"memory_index_operations",
		"consolidation_jobs",
		"consolidation_receipts",
		"request_receipts",
		"seed_outcome_basis_links",
		"seed_basis_links",
		"seed_versions",
		"disposition_seeds",
		"recollection_basis_links",
		"recollection_versions",
		"recollections",
		"outcome_events",
		"episode_links",
		"episodes",
		"source_events",
	}
}
