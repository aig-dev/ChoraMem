-- NULL remains the ordinary reversible processing lifecycle.
ALTER TABLE processing_controls
 ADD COLUMN IF NOT EXISTS retirement_ref text COLLATE "C"
 CHECK (retirement_ref IS NULL OR (NOT enabled AND OCTET_LENGTH(retirement_ref) BETWEEN 1 AND 384));
