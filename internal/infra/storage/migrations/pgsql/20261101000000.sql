-- No-op. This version used to run migration:zero-deleted-accounts, which reads
-- accounts through the current repository queries; those name the kind and
-- negative_limit columns 20261208000000 adds, so the step now runs at
-- 20261208000001. Databases that already ran it here run it again there,
-- which is a no-op (idempotent).
SELECT 1;
