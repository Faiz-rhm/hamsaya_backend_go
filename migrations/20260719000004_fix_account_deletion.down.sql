-- Keep historical review rows that refer to already-purged accounts.
ALTER TABLE account_deletion_requests ADD CONSTRAINT account_deletion_requests_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE NOT VALID;
