ALTER TABLE account_deletion_requests ADD COLUMN database_deleted_at TIMESTAMPTZ;

CREATE TABLE account_media_uploads (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    url TEXT PRIMARY KEY,
    cached BOOLEAN NOT NULL
);
CREATE INDEX account_media_uploads_user_idx ON account_media_uploads (user_id);

CREATE TABLE account_deletion_media (
    user_id UUID NOT NULL,
    url TEXT PRIMARY KEY,
    cached BOOLEAN NOT NULL,
    retry_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX account_deletion_media_user_idx ON account_deletion_media (user_id);
CREATE INDEX account_deletion_media_retry_idx ON account_deletion_media (retry_at);

CREATE FUNCTION post_owner_is_active(author_id UUID, owner_business_id UUID)
RETURNS BOOLEAN LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (
        SELECT 1 FROM users u
        WHERE u.deleted_at IS NOT NULL AND u.id IN (
            author_id, (SELECT b.user_id FROM business_profiles b WHERE b.id = owner_business_id)
        )
    );
$$;
