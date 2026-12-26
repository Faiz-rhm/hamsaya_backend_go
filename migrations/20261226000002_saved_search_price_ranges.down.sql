ALTER TABLE saved_sale_searches
    DROP CONSTRAINT saved_sale_search_price_range,
    DROP CONSTRAINT saved_sale_search_filters,
    DROP CONSTRAINT saved_sale_searches_check;

ALTER TABLE saved_sale_searches
    DROP COLUMN min_price,
    DROP COLUMN max_price,
    DROP COLUMN currency;

ALTER TABLE saved_sale_searches
    ADD CONSTRAINT saved_sale_search_filters UNIQUE NULLS NOT DISTINCT
        (user_id, query, category_id, free_only, discount_only, latitude, longitude, radius_km),
    ADD CONSTRAINT saved_sale_searches_check CHECK (
        query <> '' OR category_id IS NOT NULL OR free_only OR discount_only OR radius_km IS NOT NULL
    );
