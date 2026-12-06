-- Durable processing intent. Only an explicit future all-provider barrier may
-- advance applied_generation; staging an intent alone is never an acknowledgement.
CREATE TABLE IF NOT EXISTS processing_controls (
    controller_ref VARBINARY(384) PRIMARY KEY,
    generation BIGINT NOT NULL,
    enabled BOOLEAN NOT NULL,
    applied_generation BIGINT NOT NULL DEFAULT 0,
    CHECK (enabled IN (0, 1)),
    CHECK (OCTET_LENGTH(controller_ref) BETWEEN 1 AND 384),
    CHECK (generation > 0),
    CHECK (applied_generation >= 0 AND applied_generation <= generation)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
