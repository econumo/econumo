# Task 2 report
Implemented: migrations 20261205000000 (sqlite+pgsql), sqlc queries notifications.sql/telegram.sql for both engines (incl. lease acquire/renew/fence, claim/finish/expire, rekey, purge pieces, telegram link/code/pairing/offset), regenerated sqlc, model/notification.go + notification_dto.go.
Notes for Task 4:
- Repo-wide Decimal type is vo.DecimalNumber (brief said vo.Decimal); models use *vo.DecimalNumber.
- Validate() errors reuse existing code common.out_of_range (no new locale keys).
- Attempts columns are SMALLINT (int16 in both engines); bigints are int64.
- Lock: LockNotificationRow (pgsql FOR UPDATE; sqlite plain select).
- Purge order: DeleteStaleNotificationCandidates, DeleteOrphanNotifications (all states), DeleteExpiredNotificationDeliveries BEFORE ClearExpiredNotificationFacts (both select by payment_date < cutoff).
- FinishNotificationDelivery fenced by claim_id only (keeps claim_id, clears claim_until).
- Lease: AcquireNotificationLease is UPDATE..RETURNING generation (sql.ErrNoRows = not acquired); FenceNotificationLease is a no-op UPDATE that takes the row lock.
- telegram_links: unique(user_id) and unique(chat_id) as in spec; GetTelegramLinkByChat filters bot_id+chat_id.
- Telegram link ids/payment ids are UUID on pgsql, TEXT on sqlite.
Tests: go build ./..., go vet model, go test ./internal/infra/storage/... ./internal/test/dbtest/... ./internal/test/archtest ./internal/model pass on sqlite; storage migrations/dbtest/pgsql pass with DBTEST_ENGINE=pgsql against postgres:17 (docker, port 55433, since stopped).

## Fix report
- ListNotificationsByUserStates now uses sqlc.arg(user_id)/sqlc.arg(states) with the tags.sql json_each pattern (sqlite) in both engines; both generate identical ListNotificationsByUserStatesParams{UserID, States}.
- Compared all method signatures of gen/sqlite vs gen/pgsql for notifications.sql.go and telegram.sql.go: identical; no sqlc.arg left in generated SQL.
- FinishNotificationDelivery also requires status IN ('sending','unknown'); RekeyNotification sets updated_at (new 2nd param).
- Added internal/infra/storage/sqlc/notifications_smoke_test.go (list by states + lease acquire, per engine).
- Ran: go test -count=1 ./internal/infra/storage/... on sqlite; smoke test + storage packages with DBTEST_ENGINE=pgsql on postgres:17 docker: all pass.
