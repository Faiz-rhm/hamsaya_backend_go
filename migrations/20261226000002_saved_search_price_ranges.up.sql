ALTER TABLE saved_sale_searches
    ADD COLUMN min_price NUMERIC(15,2),
    ADD COLUMN max_price NUMERIC(15,2),
    ADD COLUMN currency VARCHAR(3);

ALTER TABLE saved_sale_searches
    DROP CONSTRAINT saved_sale_search_filters,
    DROP CONSTRAINT saved_sale_searches_check,
    ADD CONSTRAINT saved_sale_searches_check CHECK (
        query <> '' OR category_id IS NOT NULL OR free_only OR discount_only OR radius_km IS NOT NULL
        OR min_price IS NOT NULL OR max_price IS NOT NULL
    ),
    ADD CONSTRAINT saved_sale_search_filters UNIQUE NULLS NOT DISTINCT
        (user_id, query, category_id, free_only, discount_only, latitude, longitude,
         radius_km, min_price, max_price, currency),
    ADD CONSTRAINT saved_sale_search_price_range CHECK (
        (min_price IS NULL OR min_price >= 0) AND (max_price IS NULL OR max_price >= 0)
        AND (min_price IS NULL OR max_price IS NULL OR min_price <= max_price)
        AND ((min_price IS NULL AND max_price IS NULL AND currency IS NULL)
          OR ((min_price IS NOT NULL OR max_price IS NOT NULL) AND currency IN ('AFN','USD')))
    );
