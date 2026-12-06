-- Source provenance and first admission are immutable; no historical admission is inferred.
ALTER TABLE source_events ADD COLUMN IF NOT EXISTS processing_sources JSONB;
ALTER TABLE source_events ADD COLUMN IF NOT EXISTS processing_admission JSONB;

-- Frozen authorization belongs to the existing durable Job.
ALTER TABLE consolidation_jobs ADD COLUMN IF NOT EXISTS processing_snapshot JSONB;
ALTER TABLE recollection_versions ADD COLUMN IF NOT EXISTS processing_sources JSONB;
ALTER TABLE seed_versions ADD COLUMN IF NOT EXISTS processing_sources JSONB;
ALTER TABLE memory_index_operations ADD COLUMN IF NOT EXISTS processing_snapshot JSONB;
ALTER TABLE memory_contexts ADD COLUMN IF NOT EXISTS processing_snapshot JSONB;
