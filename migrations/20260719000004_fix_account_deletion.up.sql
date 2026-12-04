-- Keep the review record when the underlying account is deleted.
ALTER TABLE account_deletion_requests DROP CONSTRAINT account_deletion_requests_user_id_fkey;
-- Older versions marked a soft-deletion as complete even though the account still existed.
UPDATE account_deletion_requests r SET status='approved', completed_at=NULL
WHERE status='completed' AND EXISTS (SELECT 1 FROM users u WHERE u.id=r.user_id);
