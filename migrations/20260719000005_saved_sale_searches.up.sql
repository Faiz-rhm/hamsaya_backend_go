CREATE TABLE saved_sale_searches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    query VARCHAR(120) NOT NULL DEFAULT '',
    category_id UUID REFERENCES sell_categories(id) ON DELETE CASCADE,
    free_only BOOLEAN NOT NULL DEFAULT false,
    discount_only BOOLEAN NOT NULL DEFAULT false,
    latitude DOUBLE PRECISION,
    longitude DOUBLE PRECISION,
    radius_km DOUBLE PRECISION,
    locale VARCHAR(2) NOT NULL DEFAULT 'en' CHECK (locale IN ('en','fa','ps')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT saved_sale_search_filters UNIQUE NULLS NOT DISTINCT
        (user_id, query, category_id, free_only, discount_only, latitude, longitude, radius_km),
    CHECK (query <> '' OR category_id IS NOT NULL OR free_only OR discount_only OR radius_km IS NOT NULL),
    CHECK (num_nonnulls(latitude, longitude, radius_km) IN (0,3)),
    CHECK (latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180 AND radius_km > 0 AND radius_km <= 200)
);

CREATE INDEX saved_sale_search_active_posts_idx ON posts (created_at)
    WHERE type='SELL' AND status AND NOT sold AND deleted_at IS NULL;

CREATE TABLE saved_sale_search_deliveries (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    post_id UUID NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    delivered_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, post_id)
);

CREATE FUNCTION record_saved_sale_search_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Preserve deduplication after the user dismisses the notification.
    INSERT INTO saved_sale_search_deliveries (user_id, post_id) VALUES (NEW.user_id, (NEW.data->>'post_id')::uuid);
    RETURN NEW;
END;
$$;

CREATE TRIGGER saved_sale_search_delivery AFTER INSERT ON notifications
    FOR EACH ROW WHEN (NEW.type='SAVED_SEARCH_MATCH') EXECUTE FUNCTION record_saved_sale_search_delivery();
