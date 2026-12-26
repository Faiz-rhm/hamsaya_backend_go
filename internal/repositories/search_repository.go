package repositories

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/pkg/database"
	"github.com/jackc/pgx/v5/pgtype"
)

// SearchRepository defines the interface for search operations
type SearchRepository interface {
	SearchPosts(ctx context.Context, filter *models.SearchFilter) ([]*models.Post, error)
	SearchUsers(ctx context.Context, filter *models.SearchFilter) ([]*models.Profile, error)
	SearchBusinesses(ctx context.Context, filter *models.SearchFilter) ([]*models.BusinessProfile, error)
	GetDiscoverPosts(ctx context.Context, lat, lng, radiusKm float64, postType *models.PostType, limit int) ([]*models.Post, error)
	GetDiscoverBusinesses(ctx context.Context, lat, lng, radiusKm float64, limit int) ([]*models.BusinessProfile, error)
}

type searchRepository struct {
	db *database.DB
}

// NewSearchRepository creates a new search repository
func NewSearchRepository(db *database.DB) SearchRepository {
	return &searchRepository{db: db}
}

func usesArabicScript(query string) bool {
	return strings.ContainsFunc(query, func(r rune) bool { return unicode.In(r, unicode.Arabic) })
}

// SearchPosts searches for posts using full-text search
func (r *searchRepository) SearchPosts(ctx context.Context, filter *models.SearchFilter) ([]*models.Post, error) {
	args := []interface{}{}
	argCount := 1

	// Explicit column list (mirrors scanArgs order). Avoids `p.*` so adding
	// columns to the posts table — e.g. the search_vector tsvector — does not
	// break this query without a corresponding scan-target update.
	query := `
		SELECT DISTINCT
			p.id, p.user_id, p.business_id, p.original_post_id, p.category_id,
			p.title, p.description, p.type, p.status, p.visibility,
			p.currency, p.price, p.discount, p.free, p.sold, p.is_promoted, p.country_code, p.contact_no, p.is_location,
			p.start_date, p.start_time, p.end_date, p.end_time, p.event_state, p.interested_count, p.going_count, p.expired_at,
			ST_X(p.address_location::geometry), ST_Y(p.address_location::geometry),
			ST_X(p.user_location::geometry), ST_Y(p.user_location::geometry),
			p.country, p.province, p.district, p.neighborhood,
			p.total_comments, p.total_likes, p.total_shares,
			p.created_at, p.updated_at, p.deleted_at
	`

	// Add distance calculation if location provided (add location args first)
	hasLocation := filter.Latitude != nil && filter.Longitude != nil
	if hasLocation {
		query += fmt.Sprintf(`,
			ST_Distance(
				p.address_location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography
			) / 1000 as distance`, argCount, argCount+1)
		args = append(args, *filter.Longitude, *filter.Latitude)
		argCount += 2
	}

	query += `
		FROM posts p
		WHERE p.deleted_at IS NULL
			AND post_owner_is_active(p.user_id, p.business_id)
			AND p.status = true
			AND (p.type != 'SELL' OR p.sold = false)
	`

	// Full-text search using tsvector/tsquery (GIN indexed) for performance at scale.
	// Falls back to ILIKE for short queries where full-text may be too strict.
	if filter.Query != "" {
		if usesArabicScript(filter.Query) {
			query += fmt.Sprintf(` AND normalize_local_search(coalesce(p.title, '') || ' ' || coalesce(p.description, ''))
				LIKE ('%%' || NULLIF(normalize_local_search($%d), '') || '%%') ESCAPE '\'`, argCount)
			args = append(args, EscapeLike(filter.Query))
		} else if utf8.RuneCountInString(filter.Query) >= 3 {
			// Use PostgreSQL full-text search with tsquery
			query += fmt.Sprintf(`
				AND p.search_vector @@ plainto_tsquery('english', $%d)
			`, argCount)
			args = append(args, filter.Query)
		} else {
			// Short queries: use prefix match with ILIKE
			searchTerm := "%" + EscapeLike(strings.ToLower(filter.Query)) + "%"
			query += fmt.Sprintf(`
				AND (LOWER(p.title) LIKE $%d ESCAPE '\' OR LOWER(p.description) LIKE $%d ESCAPE '\')
			`, argCount, argCount)
			args = append(args, searchTerm)
		}
		argCount++
	}

	// Location-based filtering (radius constraint)
	if hasLocation && filter.RadiusKm != nil {
		query += fmt.Sprintf(`
			AND p.address_location IS NOT NULL
			AND ST_DWithin(
				p.address_location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography,
				$%d
			)
		`, argCount, argCount+1, argCount+2)
		args = append(args, *filter.Longitude, *filter.Latitude, *filter.RadiusKm*1000)
		argCount += 3
	}

	if filter.UserID != nil && *filter.UserID != "" {
		query += fmt.Sprintf(" AND can_view_post_audience(p.visibility, p.user_id, $%d::uuid)", argCount)
		args = append(args, *filter.UserID)
		argCount++
	} else {
		query += " AND can_view_post_audience(p.visibility, p.user_id, NULL)"
	}

	// Order by relevance and recency
	if hasLocation {
		query += ` ORDER BY distance ASC, p.created_at DESC`
	} else {
		query += ` ORDER BY p.created_at DESC`
	}

	// Pagination
	query += fmt.Sprintf(` LIMIT $%d OFFSET $%d`, argCount, argCount+1)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to search posts: %w", err)
	}
	defer rows.Close()

	var posts []*models.Post
	for rows.Next() {
		post := &models.Post{}
		var addressLng, addressLat, userLng, userLat *float64
		var distance *float64

		scanArgs := []interface{}{
			&post.ID,
			&post.UserID,
			&post.BusinessID,
			&post.OriginalPostID,
			&post.CategoryID,
			&post.Title,
			&post.Description,
			&post.Type,
			&post.Status,
			&post.Visibility,
			&post.Currency,
			&post.Price,
			&post.Discount,
			&post.Free,
			&post.Sold,
			&post.IsPromoted,
			&post.CountryCode,
			&post.ContactNo,
			&post.IsLocation,
			&post.StartDate,
			&post.StartTime,
			&post.EndDate,
			&post.EndTime,
			&post.EventState,
			&post.InterestedCount,
			&post.GoingCount,
			&post.ExpiredAt,
			&addressLng, &addressLat, &userLng, &userLat,
			&post.Country,
			&post.Province,
			&post.District,
			&post.Neighborhood,
			&post.TotalComments,
			&post.TotalLikes,
			&post.TotalShares,
			&post.CreatedAt,
			&post.UpdatedAt,
			&post.DeletedAt,
		}

		if filter.Latitude != nil && filter.Longitude != nil {
			scanArgs = append(scanArgs, &distance)
		}

		if err := rows.Scan(scanArgs...); err != nil {
			return nil, fmt.Errorf("failed to scan post: %w", err)
		}

		scanPostLocations(addressLng, addressLat, userLng, userLat, post)
		posts = append(posts, post)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating posts: %w", err)
	}

	return posts, nil
}

// SearchUsers searches for users using full-text search
func (r *searchRepository) SearchUsers(ctx context.Context, filter *models.SearchFilter) ([]*models.Profile, error) {
	query := `
		SELECT p.id, p.first_name, p.last_name, p.avatar, p.avatar_color, p.cover, p.about, p.gender, p.dob, p.website,
			ST_X(p.location::geometry) as longitude,
			ST_Y(p.location::geometry) as latitude,
			p.country, p.province, p.district, p.neighborhood, p.is_complete,
			p.created_at, p.updated_at, p.deleted_at,
			u.email,
			(SELECT COUNT(*) FROM user_follows WHERE following_id = p.id) as follower_count,
			(SELECT COUNT(*) FROM user_follows WHERE follower_id = p.id) as following_count
		FROM profiles p
		JOIN users u ON u.id = p.id
		WHERE p.deleted_at IS NULL
			AND u.deleted_at IS NULL
			-- Exclude accounts that shouldn't surface in user search (chat /
			-- tag / mention): incomplete profiles, deactivated accounts, and
			-- currently-suspended (locked) users.
			AND p.is_complete = TRUE
			AND u.is_active = TRUE
			AND (u.locked_until IS NULL OR u.locked_until <= NOW())
	`

	args := []interface{}{}
	argCount := 1

	// Search on name using ILIKE with prefix match for user names
	if filter.Query != "" {
		searchTerm := "%" + EscapeLike(strings.ToLower(filter.Query)) + "%"
		query += fmt.Sprintf(`
			AND (
				LOWER(p.first_name) LIKE $%d ESCAPE '\'
				OR LOWER(p.last_name) LIKE $%d ESCAPE '\'
				OR LOWER(CONCAT(p.first_name, ' ', p.last_name)) LIKE $%d ESCAPE '\'
			)
		`, argCount, argCount, argCount)
		args = append(args, searchTerm)
		argCount++
	}

	// Location-based filtering
	if filter.Latitude != nil && filter.Longitude != nil && filter.RadiusKm != nil {
		query += fmt.Sprintf(`
			AND p.location IS NOT NULL
			AND ST_DWithin(
				p.location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography,
				$%d
			)
		`, argCount, argCount+1, argCount+2)
		args = append(args, *filter.Longitude, *filter.Latitude, *filter.RadiusKm*1000)
		argCount += 3
	}

	// Order by follower count for relevance
	query += ` ORDER BY follower_count DESC`

	// Pagination
	query += fmt.Sprintf(` LIMIT $%d OFFSET $%d`, argCount, argCount+1)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to search users: %w", err)
	}
	defer rows.Close()

	var profiles []*models.Profile
	for rows.Next() {
		profile := &models.Profile{}
		var email string
		var lat, lng *float64
		var followerCount, followingCount int

		err := rows.Scan(
			&profile.ID,
			&profile.FirstName,
			&profile.LastName,
			&profile.Avatar,
			&profile.AvatarColor,
			&profile.Cover,
			&profile.About,
			&profile.Gender,
			&profile.DOB,
			&profile.Website,
			&lng,
			&lat,
			&profile.Country,
			&profile.Province,
			&profile.District,
			&profile.Neighborhood,
			&profile.IsComplete,
			&profile.CreatedAt,
			&profile.UpdatedAt,
			&profile.DeletedAt,
			&email,
			&followerCount,
			&followingCount,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan profile: %w", err)
		}

		if lat != nil && lng != nil {
			profile.Location = &pgtype.Point{
				P:     pgtype.Vec2{X: *lng, Y: *lat},
				Valid: true,
			}
		}
		profiles = append(profiles, profile)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating profiles: %w", err)
	}

	return profiles, nil
}

// SearchBusinesses searches for businesses using full-text search
func (r *searchRepository) SearchBusinesses(ctx context.Context, filter *models.SearchFilter) ([]*models.BusinessProfile, error) {
	query := `
		SELECT DISTINCT
			bp.id, bp.user_id, bp.name, bp.license_no, bp.description, bp.address,
			bp.phone_number, bp.email, bp.website, bp.avatar, bp.cover, bp.status,
			bp.additional_info, bp.country, bp.province,
			bp.district, bp.neighborhood, bp.show_location, bp.total_views,
			bp.total_follow, bp.created_at, bp.updated_at, bp.deleted_at,
			ST_Y(bp.address_location::geometry) as latitude,
			ST_X(bp.address_location::geometry) as longitude
	`

	args := []interface{}{}
	argCount := 1
	hasLocation := filter.Latitude != nil && filter.Longitude != nil

	// Add distance calculation if location provided. The placeholders use the
	// running argCount and the lng/lat args are appended HERE — previously the
	// indices were computed from len(filter.Query) and the args were never
	// appended at this point, so the $N numbers never matched and any location
	// business search 500'd (pgx "placeholder out of range"). Mirrors SearchPosts.
	if hasLocation {
		query += fmt.Sprintf(`,
			ST_Distance(
				bp.address_location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography
			) / 1000 as distance`, argCount, argCount+1)
		args = append(args, *filter.Longitude, *filter.Latitude)
		argCount += 2
	}

	query += `
		FROM business_profiles bp
		WHERE bp.deleted_at IS NULL
			AND bp.status = true
	`

	// Full-text search using tsvector/tsquery (GIN indexed) for performance at scale.
	if filter.Query != "" {
		if usesArabicScript(filter.Query) {
			query += fmt.Sprintf(` AND normalize_local_search(coalesce(bp.name, '') || ' ' || coalesce(bp.description, '') || ' ' || coalesce(bp.address, ''))
				LIKE ('%%' || NULLIF(normalize_local_search($%d), '') || '%%') ESCAPE '\'`, argCount)
			args = append(args, EscapeLike(filter.Query))
		} else if utf8.RuneCountInString(filter.Query) >= 3 {
			query += fmt.Sprintf(`
				AND bp.search_vector @@ plainto_tsquery('english', $%d)
			`, argCount)
			args = append(args, filter.Query)
		} else {
			searchTerm := "%" + EscapeLike(strings.ToLower(filter.Query)) + "%"
			query += fmt.Sprintf(`
				AND (LOWER(bp.name) LIKE $%d ESCAPE '\' OR LOWER(bp.description) LIKE $%d ESCAPE '\' OR LOWER(bp.address) LIKE $%d ESCAPE '\')
			`, argCount, argCount, argCount)
			args = append(args, searchTerm)
		}
		argCount++
	}

	// Location-based filtering
	if filter.Latitude != nil && filter.Longitude != nil && filter.RadiusKm != nil {
		query += fmt.Sprintf(`
			AND bp.address_location IS NOT NULL
			AND ST_DWithin(
				bp.address_location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography,
				$%d
			)
		`, argCount, argCount+1, argCount+2)
		args = append(args, *filter.Longitude, *filter.Latitude, *filter.RadiusKm*1000)
		argCount += 3
	}

	// Order by relevance
	if filter.Latitude != nil && filter.Longitude != nil {
		query += ` ORDER BY distance ASC, bp.total_follow DESC`
	} else {
		query += ` ORDER BY bp.total_follow DESC`
	}

	// Pagination
	query += fmt.Sprintf(` LIMIT $%d OFFSET $%d`, argCount, argCount+1)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to search businesses: %w", err)
	}
	defer rows.Close()

	var businesses []*models.BusinessProfile
	for rows.Next() {
		business := &models.BusinessProfile{}
		var lat, lng *float64
		var distance *float64

		scanArgs := []interface{}{
			&business.ID,
			&business.UserID,
			&business.Name,
			&business.LicenseNo,
			&business.Description,
			&business.Address,
			&business.PhoneNumber,
			&business.Email,
			&business.Website,
			&business.Avatar,
			&business.Cover,
			&business.Status,
			&business.AdditionalInfo,
			&business.Country,
			&business.Province,
			&business.District,
			&business.Neighborhood,
			&business.ShowLocation,
			&business.TotalViews,
			&business.TotalFollow,
			&business.CreatedAt,
			&business.UpdatedAt,
			&business.DeletedAt,
			&lat,
			&lng,
		}

		if filter.Latitude != nil && filter.Longitude != nil {
			scanArgs = append(scanArgs, &distance)
		}

		if err := rows.Scan(scanArgs...); err != nil {
			return nil, fmt.Errorf("failed to scan business: %w", err)
		}

		// Build AddressLocation from lat/lng
		if lat != nil && lng != nil {
			business.AddressLocation = &pgtype.Point{
				P:     pgtype.Vec2{X: *lng, Y: *lat},
				Valid: true,
			}
		}

		businesses = append(businesses, business)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating businesses: %w", err)
	}

	return businesses, nil
}

// GetDiscoverPosts gets posts within a radius for map discovery.
// We select location as ST_X/ST_Y (not raw geography) because pgx cannot scan PostGIS geography into pgtype.Point.
func (r *searchRepository) GetDiscoverPosts(ctx context.Context, lat, lng, radiusKm float64, postType *models.PostType, limit int) ([]*models.Post, error) {
	query := `
		SELECT
			p.id, p.user_id, p.business_id, p.original_post_id, p.category_id,
			p.title, p.description, p.type, p.status, p.visibility,
			p.currency, p.price, p.discount, p.free, p.sold, p.is_promoted, p.country_code, p.contact_no, p.is_location,
			p.start_date, p.start_time, p.end_date, p.end_time, p.event_state, p.interested_count, p.going_count, p.expired_at,
			ST_X(p.address_location::geometry)::double precision, ST_Y(p.address_location::geometry)::double precision,
			ST_X(p.user_location::geometry)::double precision, ST_Y(p.user_location::geometry)::double precision,
			p.country, p.province, p.district, p.neighborhood,
			p.total_comments, p.total_likes, p.total_shares,
			p.created_at, p.updated_at, p.deleted_at,
			ST_Distance(
				p.address_location::geography,
				ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography
			) / 1000 as distance
		FROM posts p
		WHERE p.deleted_at IS NULL
			AND post_owner_is_active(p.user_id, p.business_id)
			AND p.status = true
			AND p.type IN ('EVENT', 'SELL')
			AND can_view_post_audience(p.visibility, p.user_id, NULL)
			AND (p.type != 'SELL' OR p.sold = false)
			AND p.address_location IS NOT NULL
			AND ST_DWithin(
				p.address_location::geography,
				ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography,
				$3
			)
	`

	args := []interface{}{lng, lat, radiusKm * 1000}

	if postType != nil {
		query += fmt.Sprintf(` AND p.type = $%d`, len(args)+1)
		args = append(args, *postType)
	}

	query += ` ORDER BY distance ASC`

	if limit > 0 {
		query += fmt.Sprintf(` LIMIT $%d`, len(args)+1)
		args = append(args, limit)
	}

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get discover posts: %w", err)
	}
	defer rows.Close()

	var posts []*models.Post
	for rows.Next() {
		post := &models.Post{}
		var addrLng, addrLat, userLng, userLat *float64
		var distance *float64

		err := rows.Scan(
			&post.ID,
			&post.UserID,
			&post.BusinessID,
			&post.OriginalPostID,
			&post.CategoryID,
			&post.Title,
			&post.Description,
			&post.Type,
			&post.Status,
			&post.Visibility,
			&post.Currency,
			&post.Price,
			&post.Discount,
			&post.Free,
			&post.Sold,
			&post.IsPromoted,
			&post.CountryCode,
			&post.ContactNo,
			&post.IsLocation,
			&post.StartDate,
			&post.StartTime,
			&post.EndDate,
			&post.EndTime,
			&post.EventState,
			&post.InterestedCount,
			&post.GoingCount,
			&post.ExpiredAt,
			&addrLng,
			&addrLat,
			&userLng,
			&userLat,
			&post.Country,
			&post.Province,
			&post.District,
			&post.Neighborhood,
			&post.TotalComments,
			&post.TotalLikes,
			&post.TotalShares,
			&post.CreatedAt,
			&post.UpdatedAt,
			&post.DeletedAt,
			&distance,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan post: %w", err)
		}
		if addrLng != nil && addrLat != nil {
			post.AddressLocation = &pgtype.Point{P: pgtype.Vec2{X: *addrLng, Y: *addrLat}, Valid: true}
		}
		if userLng != nil && userLat != nil {
			post.UserLocation = &pgtype.Point{P: pgtype.Vec2{X: *userLng, Y: *userLat}, Valid: true}
		}

		posts = append(posts, post)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating posts: %w", err)
	}

	return posts, nil
}

// GetDiscoverBusinesses gets businesses within a radius for map discovery
func (r *searchRepository) GetDiscoverBusinesses(ctx context.Context, lat, lng, radiusKm float64, limit int) ([]*models.BusinessProfile, error) {
	query := `
		SELECT
			bp.id, bp.user_id, bp.name, bp.license_no, bp.description, bp.address,
			bp.phone_number, bp.email, bp.website, bp.avatar, bp.cover, bp.status,
			bp.additional_info, bp.country, bp.province,
			bp.district, bp.neighborhood, bp.show_location, bp.total_views,
			bp.total_follow, bp.created_at, bp.updated_at, bp.deleted_at,
			ST_Y(bp.address_location::geometry) as latitude,
			ST_X(bp.address_location::geometry) as longitude,
			ST_Distance(
				bp.address_location::geography,
				ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography
			) / 1000 as distance
		FROM business_profiles bp
		WHERE bp.deleted_at IS NULL
			AND bp.status = true
			AND bp.address_location IS NOT NULL
			AND bp.show_location = true
			AND ST_DWithin(
				bp.address_location::geography,
				ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography,
				$3
			)
		ORDER BY distance ASC
		LIMIT $4
	`

	rows, err := r.db.Pool.Query(ctx, query, lng, lat, radiusKm*1000, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get discover businesses: %w", err)
	}
	defer rows.Close()

	var businesses []*models.BusinessProfile
	for rows.Next() {
		business := &models.BusinessProfile{}
		var bLat, bLng, distance *float64

		err := rows.Scan(
			&business.ID,
			&business.UserID,
			&business.Name,
			&business.LicenseNo,
			&business.Description,
			&business.Address,
			&business.PhoneNumber,
			&business.Email,
			&business.Website,
			&business.Avatar,
			&business.Cover,
			&business.Status,
			&business.AdditionalInfo,
			&business.Country,
			&business.Province,
			&business.District,
			&business.Neighborhood,
			&business.ShowLocation,
			&business.TotalViews,
			&business.TotalFollow,
			&business.CreatedAt,
			&business.UpdatedAt,
			&business.DeletedAt,
			&bLat,
			&bLng,
			&distance,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan business: %w", err)
		}

		if bLat != nil && bLng != nil {
			business.AddressLocation = &pgtype.Point{
				P:     pgtype.Vec2{X: *bLng, Y: *bLat},
				Valid: true,
			}
		}

		businesses = append(businesses, business)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating businesses: %w", err)
	}

	return businesses, nil
}
