-- Run against a disposable PostGIS database. Keep all fixture DDL inside one isolated transaction.
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE SCHEMA audience_test;
SET LOCAL search_path = audience_test, public;
CREATE TABLE profiles (
  id uuid PRIMARY KEY, location geography(Point, 4326), country text, province text,
  district text, neighborhood text, deleted_at timestamptz
);
CREATE TABLE posts (title text, description text, deleted_at timestamptz, status boolean);
CREATE TABLE business_profiles (name text, description text, address text, deleted_at timestamptz, status boolean);

\ir ../20260719000001_enforce_post_audiences.up.sql
\ir ../20260719000002_add_local_script_search.up.sql

INSERT INTO profiles VALUES
  ('00000000-0000-0000-0000-000000000001', 'SRID=4326;POINT(69.17 34.53)', 'Afghanistan', 'Kabul', 'District 1', 'Shahr-e Naw', NULL),
  ('00000000-0000-0000-0000-000000000002', 'SRID=4326;POINT(69.18 34.53)', 'afghanistan', 'Kabul', 'District 1', ' shahr-e naw ', NULL),
  ('00000000-0000-0000-0000-000000000003', 'SRID=4326;POINT(69.19 34.53)', 'Afghanistan', 'Kabul', 'District 2', 'Shahr-e Naw', NULL),
  ('00000000-0000-0000-0000-000000000004', 'SRID=4326;POINT(69.7 34.53)', 'Afghanistan', 'Kabul', 'District 3', 'Unknown', NULL),
  ('00000000-0000-0000-0000-000000000005', NULL, NULL, NULL, NULL, NULL, NULL);

DO $$
DECLARE
  author uuid := '00000000-0000-0000-0000-000000000001';
  neighbor uuid := '00000000-0000-0000-0000-000000000002';
  nearby uuid := '00000000-0000-0000-0000-000000000003';
  distant uuid := '00000000-0000-0000-0000-000000000004';
  incomplete uuid := '00000000-0000-0000-0000-000000000005';
BEGIN
  IF can_view_post_audience('PUBLIC', author, NULL) IS NOT TRUE
     OR can_view_post_audience('PRIVATE', author, NULL) IS NOT FALSE
     OR can_view_post_audience('PRIVATE', author, author) IS NOT TRUE
     OR can_view_post_audience('PRIVATE', author, neighbor) IS NOT TRUE
     OR can_view_post_audience('PRIVATE', author, nearby) IS NOT FALSE
     OR can_view_post_audience('FRIENDS', author, nearby) IS NOT TRUE
     OR can_view_post_audience('FRIENDS', author, distant) IS NOT FALSE
     OR can_view_post_audience('FRIENDS', author, incomplete) IS NOT FALSE THEN
    RAISE EXCEPTION 'Unexpected neighborhood audience result';
  END IF;
  IF normalize_local_search('كتاب‌خانه ١٢٣') <> normalize_local_search('کتابخانه ۱۲۳')
     OR normalize_local_search('پښتو') <> 'پښتو' THEN
    RAISE EXCEPTION 'Unexpected local-script normalization';
  END IF;
END;
$$;

\ir ../20260719000002_add_local_script_search.down.sql
\ir ../20260719000001_enforce_post_audiences.down.sql
DROP SCHEMA audience_test CASCADE;
