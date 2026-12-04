-- Use authenticated accounts' saved neighborhoods. Query/map coordinates and
-- the location attached to a post do not determine who may read it.
CREATE FUNCTION can_view_post_audience(audience text, author_id uuid, viewer_id uuid)
RETURNS boolean
LANGUAGE sql STABLE
AS $$
    SELECT CASE
        WHEN audience IS NULL OR audience IN ('PUBLIC', 'VIEW_ONLY') THEN true
        WHEN viewer_id IS NULL THEN false
        WHEN author_id = viewer_id THEN true
        WHEN audience = 'FRIENDS' THEN EXISTS (
            SELECT 1 FROM profiles author JOIN profiles viewer ON viewer.id = viewer_id
            WHERE author.id = author_id AND author.deleted_at IS NULL AND viewer.deleted_at IS NULL
              AND ST_DWithin(author.location, viewer.location, 5000)
        )
        WHEN audience = 'PRIVATE' THEN EXISTS (
            SELECT 1 FROM profiles author JOIN profiles viewer ON viewer.id = viewer_id
            WHERE author.id = author_id AND author.deleted_at IS NULL AND viewer.deleted_at IS NULL
              AND NULLIF(lower(btrim(author.country)), '') = NULLIF(lower(btrim(viewer.country)), '')
              AND NULLIF(lower(btrim(author.province)), '') = NULLIF(lower(btrim(viewer.province)), '')
              AND NULLIF(lower(btrim(author.district)), '') = NULLIF(lower(btrim(viewer.district)), '')
              AND NULLIF(lower(btrim(author.neighborhood)), '') = NULLIF(lower(btrim(viewer.neighborhood)), '')
        )
        ELSE false
    END;
$$;
