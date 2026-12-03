-- ends_at: last day a template may fall due (NULL = never ends); completed_at: set
-- while the series is Completed (NULL = active).
ALTER TABLE recurring_transactions ADD COLUMN ends_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
ALTER TABLE recurring_transactions ADD COLUMN completed_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
