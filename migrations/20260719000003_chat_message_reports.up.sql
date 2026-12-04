ALTER TABLE user_reports ADD COLUMN message_id UUID;
CREATE UNIQUE INDEX user_reports_reporter_message_uidx ON user_reports (reported_by_id, message_id)
    WHERE message_id IS NOT NULL;
