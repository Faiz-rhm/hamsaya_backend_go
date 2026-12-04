CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE FUNCTION normalize_local_search(text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
AS $$
    SELECT lower(regexp_replace(
        translate($1, 'يك٠١٢٣٤٥٦٧٨٩۰۱۲۳۴۵۶۷۸۹', 'یک01234567890123456789'),
        U&'[\064B-\065F\0670\0640\200C\200D]', '', 'g'
    ));
$$;

CREATE INDEX idx_posts_local_script_search ON posts USING gin (
    normalize_local_search(coalesce(title, '') || ' ' || coalesce(description, '')) gin_trgm_ops
) WHERE deleted_at IS NULL AND status = true;

CREATE INDEX idx_business_local_script_search ON business_profiles USING gin (
    normalize_local_search(coalesce(name, '') || ' ' || coalesce(description, '') || ' ' || coalesce(address, '')) gin_trgm_ops
) WHERE deleted_at IS NULL AND status = true;
