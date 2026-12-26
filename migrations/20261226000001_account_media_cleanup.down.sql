DROP FUNCTION post_owner_is_active(UUID, UUID);
DROP TABLE account_deletion_media;
DROP TABLE account_media_uploads;
ALTER TABLE account_deletion_requests DROP COLUMN database_deleted_at;
