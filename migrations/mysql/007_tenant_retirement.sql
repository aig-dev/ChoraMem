-- The two additions are one atomic DDL on InnoDB.
SET @retirement_ddl = IF((SELECT COUNT(*) FROM information_schema.columns
 WHERE table_schema=DATABASE() AND table_name='processing_controls' AND column_name='retirement_ref')=0,
 'ALTER TABLE processing_controls ADD COLUMN retirement_ref VARBINARY(384) NULL, ADD CONSTRAINT retired_control_is_disabled CHECK (retirement_ref IS NULL OR (enabled=0 AND OCTET_LENGTH(retirement_ref) BETWEEN 1 AND 384))',
 'SELECT 1');
PREPARE retirement_stmt FROM @retirement_ddl;
EXECUTE retirement_stmt;
DEALLOCATE PREPARE retirement_stmt;
