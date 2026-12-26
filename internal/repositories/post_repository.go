package repositories

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/pkg/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// PostRepository defines the interface for post operations
type PostRepository interface {
	// Post CRUD
	Create(ctx context.Context, post *models.Post) error
	GetByID(ctx context.Context, postID string) (*models.Post, error)
	GetIDByPublicToken(ctx context.Context, token string) (string, error)
	CanViewAudience(ctx context.Context, postID string, viewerID string) (bool, error)
	// GetByClientToken returns an existing post created with the given
	// idempotency token for the user, or (nil, nil) if none. Backs the
	// idempotent create path for the mobile durable upload queue.
	GetByClientToken(ctx context.Context, userID, clientToken string) (*models.Post, error)
	Update(ctx context.Context, post *models.Post) error
	Delete(ctx context.Context, postID string) error

	// Attachments
	CreateAttachment(ctx context.Context, attachment *models.Attachment) error
	GetAttachmentsByPostID(ctx context.Context, postID string) ([]*models.Attachment, error)
	GetAttachmentsByPostIDs(ctx context.Context, postIDs []string) (map[string][]*models.Attachment, error)
	DeleteAttachment(ctx context.Context, attachmentID string) error
	DeleteAttachmentForPost(ctx context.Context, postID, attachmentID string) error

	// Likes
	LikePost(ctx context.Context, userID, postID string) error
	UnlikePost(ctx context.Context, userID, postID string) error
	IsLikedByUser(ctx context.Context, userID, postID string) (bool, error)
	GetPostLikes(ctx context.Context, postID string, limit, offset int) ([]*models.PostLike, error)
	// GetPostLikers returns the profiles of users who liked a post, newest
	// first, with whether viewerID follows each. For the "liked by" sheet.
	GetPostLikers(ctx context.Context, postID, viewerID string, limit, offset int) ([]*models.PostLikerResponse, error)
	// CountPostLikes / CountPostViews back the totals on the "liked by" sheet.
	CountPostLikes(ctx context.Context, postID string) (int, error)
	CountPostViews(ctx context.Context, postID string) (int, error)
	// RecordPostView records a unique viewer for a post (idempotent per user).
	RecordPostView(ctx context.Context, userID, postID string) error

	// Bookmarks
	BookmarkPost(ctx context.Context, userID, postID string) error
	UnbookmarkPost(ctx context.Context, userID, postID string) error
	IsBookmarkedByUser(ctx context.Context, userID, postID string) (bool, error)
	// GetBookmarkerIDs returns the ids of users who bookmarked the post.
	GetBookmarkerIDs(ctx context.Context, postID string) ([]string, error)
	GetUserBookmarks(ctx context.Context, userID string, limit, offset int) ([]*models.Post, error)
	GetUserEventPosts(ctx context.Context, userID string, eventState models.EventInterestState, limit, offset int) ([]*models.Post, error)

	// Shares
	SharePost(ctx context.Context, share *models.PostShare) error
	GetPostShares(ctx context.Context, postID string, limit, offset int) ([]*models.PostShare, error)

	// Feed
	GetFeed(ctx context.Context, filter *models.FeedFilter) ([]*models.Post, error)
	CountFeed(ctx context.Context, filter *models.FeedFilter) (int64, error)
	GetUserPosts(ctx context.Context, userID string, limit, offset int) ([]*models.Post, error)
	GetBusinessPosts(ctx context.Context, businessID string, limit, offset int) ([]*models.Post, error)

	// Engagement status
	GetEngagementStatus(ctx context.Context, userID, postID string) (liked, bookmarked bool, err error)
	GetEngagementStatusBatch(ctx context.Context, userID string, postIDs []string) (liked, bookmarked map[string]struct{}, err error)

	// Stats
	CountPostsByUser(ctx context.Context, userID string) (int, error)

	// GetPostsByIDs fetches multiple posts by ID in one query (for fanout feed assembly).
	GetPostsByIDs(ctx context.Context, ids []string) ([]*models.Post, error)

	// ListExpiredSellPostsNeedingNotification returns SELL posts that are expired (not sold, expired_at <= asOf)
	// and have not yet had a SELL_EXPIRED notification created. Used by the expire-sell-notify job.
	ListExpiredSellPostsNeedingNotification(ctx context.Context, asOf time.Time) ([]*models.Post, error)

	// MarkSellPostsExpired deactivates the given sell posts by setting status = false.
	// Called after SELL_EXPIRED notifications have been sent so posts are hidden from feeds.
	MarkSellPostsExpired(ctx context.Context, postIDs []string) error

	// ReactivateSellPost sets status=true, sold=false, and resets expired_at to now+30 days.
	ReactivateSellPost(ctx context.Context, postID string) error
}

// locationSelectFragment selects post location columns as four doubles instead
// of raw GEOGRAPHY(POINT) columns. pgx cannot scan PostGIS geography into
// pgtype.Point, so we extract lng/lat with ST_X/ST_Y.
const locationSelectFragment = `ST_X(address_location::geometry)::double precision, ST_Y(address_location::geometry)::double precision, ST_X(user_location::geometry)::double precision, ST_Y(user_location::geometry)::double precision`

func float8ToFloat64(f pgtype.Float8) *float64 {
	if !f.Valid {
		return nil
	}
	v := f.Float64
	return &v
}

func scanPostLocations(addrLng, addrLat, userLng, userLat *float64, post *models.Post) {
	if addrLng != nil && addrLat != nil {
		post.AddressLocation = &pgtype.Point{P: pgtype.Vec2{X: *addrLng, Y: *addrLat}, Valid: true}
	}
	if userLng != nil && userLat != nil {
		post.UserLocation = &pgtype.Point{P: pgtype.Vec2{X: *userLng, Y: *userLat}, Valid: true}
	}
}

type postRepository struct {
	db *database.DB
}

// NewPostRepository creates a new post repository
func NewPostRepository(db *database.DB) PostRepository {
	return &postRepository{db: db}
}

// pointToWKT converts a pgtype.Point to a WKT string for PostGIS geography columns.
// Returns nil if point is nil or invalid.
func pointToWKT(p *pgtype.Point) interface{} {
	if p == nil || !p.Valid {
		return nil
	}
	return fmt.Sprintf("SRID=4326;POINT(%f %f)", p.P.X, p.P.Y)
}

// Create creates a new post
func (r *postRepository) Create(ctx context.Context, post *models.Post) error {
	if post.Slug == "" {
		post.Slug = models.PublicPostSlug(post.ID, post.Title)
	}
	query := `
		INSERT INTO posts (
			id, slug, user_id, business_id, original_post_id, category_id,
			title, description, type, status, visibility,
			currency, price, discount, free, sold, is_promoted, country_code, contact_no, is_location,
			start_date, start_time, end_date, end_time, event_state, interested_count, going_count, expired_at,
			address_location, user_location, country, province, district, neighborhood,
			total_comments, total_likes, total_shares,
			created_at, updated_at, client_token
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14, $15, $16, $17, $18, $19, $20,
			$21, $22, $23, $24, $25, $26, $27, $28,
			ST_GeogFromText($29), ST_GeogFromText($30), $31, $32, $33, $34,
			$35, $36, $37,
			$38, $39, $40
		)
	`

	_, err := r.db.Pool.Exec(ctx, query,
		post.ID, post.Slug, post.UserID, post.BusinessID, post.OriginalPostID, post.CategoryID,
		post.Title, post.Description, post.Type, post.Status, post.Visibility,
		post.Currency, post.Price, post.Discount, post.Free, post.Sold, post.IsPromoted, post.CountryCode, post.ContactNo, post.IsLocation,
		post.StartDate, post.StartTime, post.EndDate, post.EndTime, post.EventState, post.InterestedCount, post.GoingCount, post.ExpiredAt,
		pointToWKT(post.AddressLocation), pointToWKT(post.UserLocation), post.Country, post.Province, post.District, post.Neighborhood,
		post.TotalComments, post.TotalLikes, post.TotalShares,
		post.CreatedAt, post.UpdatedAt, post.ClientToken,
	)

	return err
}

// GetByClientToken returns the user's post created with the given idempotency
// token, or (nil, nil) when none exists. Used to dedupe replayed creates from
// the mobile durable upload queue.
func (r *postRepository) GetByClientToken(ctx context.Context, userID, clientToken string) (*models.Post, error) {
	var postID string
	err := r.db.Pool.QueryRow(ctx, `
		SELECT id FROM posts
		WHERE user_id = $1 AND client_token = $2 AND deleted_at IS NULL
		LIMIT 1
	`, userID, clientToken).Scan(&postID)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.GetByID(ctx, postID)
}

// CanViewAudience checks current access to a restricted post.
func (r *postRepository) CanViewAudience(ctx context.Context, postID string, viewerID string) (bool, error) {
	var allowed bool
	err := r.db.Pool.QueryRow(ctx, `
		SELECT can_view_post_audience(visibility, user_id, $2::uuid)
		FROM posts WHERE id = $1 AND deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
	`, postID, viewerID).Scan(&allowed)
	return allowed, err
}

// GetByID gets a post by ID
func (r *postRepository) GetByID(ctx context.Context, postID string) (*models.Post, error) {
	query := `
		SELECT
			id, user_id, business_id, original_post_id, category_id,
			title, description, type, status, visibility,
			currency, price, discount, free, sold, is_promoted, country_code, contact_no, is_location,
			start_date, start_time, end_date, end_time, event_state, interested_count, going_count, expired_at,
			` + locationSelectFragment + `,
			country, province, district, neighborhood,
			total_comments, total_likes, total_shares,
			created_at, updated_at, deleted_at
		FROM posts
		WHERE id = $1 AND deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
	`

	post := &models.Post{}
	var addrLng, addrLat, userLng, userLat pgtype.Float8
	err := r.db.Pool.QueryRow(ctx, query, postID).Scan(
		&post.ID, &post.UserID, &post.BusinessID, &post.OriginalPostID, &post.CategoryID,
		&post.Title, &post.Description, &post.Type, &post.Status, &post.Visibility,
		&post.Currency, &post.Price, &post.Discount, &post.Free, &post.Sold, &post.IsPromoted, &post.CountryCode, &post.ContactNo, &post.IsLocation,
		&post.StartDate, &post.StartTime, &post.EndDate, &post.EndTime, &post.EventState, &post.InterestedCount, &post.GoingCount, &post.ExpiredAt,
		&addrLng, &addrLat, &userLng, &userLat,
		&post.Country, &post.Province, &post.District, &post.Neighborhood,
		&post.TotalComments, &post.TotalLikes, &post.TotalShares,
		&post.CreatedAt, &post.UpdatedAt, &post.DeletedAt,
	)
	if err == nil {
		scanPostLocations(float8ToFloat64(addrLng), float8ToFloat64(addrLat), float8ToFloat64(userLng), float8ToFloat64(userLat), post)
	}

	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("post not found")
	}

	return post, err
}

// GetIDByPublicToken resolves the non-identifying suffix embedded in a public post slug.
func (r *postRepository) GetIDByPublicToken(ctx context.Context, token string) (string, error) {
	var id string
	err := r.db.Pool.QueryRow(ctx, `SELECT id::text FROM posts WHERE substring(md5(id::text), 1, 16) = $1 AND deleted_at IS NULL LIMIT 1`, token).Scan(&id)
	return id, err
}

// Update updates a post
func (r *postRepository) Update(ctx context.Context, post *models.Post) error {
	query := `
		UPDATE posts SET
			title = $2,
			slug = $24,
			description = $3,
			visibility = $4,
			price = $5,
			discount = $6,
			free = $7,
			sold = $8,
			-- Stamp when the listing transitions to sold; clear on un-sell
			-- (resell). Keeps the "items sold" insights series accurate.
			sold_at = CASE
				WHEN $8 AND sold_at IS NULL THEN NOW()
				WHEN NOT $8 THEN NULL
				ELSE sold_at
			END,
			currency = $9,
			country_code = $10,
			contact_no = $11,
			is_location = $12,
			category_id = $13,
			start_date = $14,
			start_time = $15,
			end_date = $16,
			end_time = $17,
			address_location = ST_GeogFromText($18),
			country = $19,
			province = $20,
			district = $21,
			neighborhood = $22,
			updated_at = $23
		WHERE id = $1 AND deleted_at IS NULL
	`

	_, err := r.db.Pool.Exec(ctx, query,
		post.ID,
		post.Title,
		post.Description,
		post.Visibility,
		post.Price,
		post.Discount,
		post.Free,
		post.Sold,
		post.Currency,
		post.CountryCode,
		post.ContactNo,
		post.IsLocation,
		post.CategoryID,
		post.StartDate,
		post.StartTime,
		post.EndDate,
		post.EndTime,
		pointToWKT(post.AddressLocation),
		post.Country,
		post.Province,
		post.District,
		post.Neighborhood,
		time.Now(),
		models.PublicPostSlug(post.ID, post.Title),
	)

	return err
}

// Delete soft deletes a post
func (r *postRepository) Delete(ctx context.Context, postID string) error {
	query := `
		UPDATE posts
		SET deleted_at = $2
		WHERE id = $1 AND deleted_at IS NULL
	`

	_, err := r.db.Pool.Exec(ctx, query, postID, time.Now())
	return err
}

// CreateAttachment creates a new attachment AND auto-enqueues it for
// media moderation. The enqueue is best-effort — a queue insert failure
// must not block the attachment write (loss of moderation coverage on a
// single row is acceptable; loss of the post is not).
func (r *postRepository) CreateAttachment(ctx context.Context, attachment *models.Attachment) error {
	query := `
		INSERT INTO attachments (id, post_id, photo, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)
	`

	if _, err := r.db.Pool.Exec(ctx, query,
		attachment.ID,
		attachment.PostID,
		attachment.Photo,
		attachment.CreatedAt,
		attachment.UpdatedAt,
	); err != nil {
		return err
	}

	if _, qerr := r.db.Pool.Exec(ctx,
		`INSERT INTO media_moderation_queue (attachment_id, post_id) VALUES ($1, $2)
		 ON CONFLICT (attachment_id) DO NOTHING`,
		attachment.ID, attachment.PostID,
	); qerr != nil {
		// Best-effort. Log via a side-channel? The repository doesn't
		// have a logger; the post-create service path has one. Swallow
		// here and rely on a periodic reconciliation job (TODO) to
		// catch stragglers if the table ever drifts from attachments.
		_ = qerr
	}

	return nil
}

// GetAttachmentsByPostID gets all attachments for a post
func (r *postRepository) GetAttachmentsByPostID(ctx context.Context, postID string) ([]*models.Attachment, error) {
	query := `
		SELECT id, post_id, photo, created_at, updated_at
		FROM attachments
		WHERE post_id = $1 AND deleted_at IS NULL
		ORDER BY created_at ASC
	`

	rows, err := r.db.Pool.Query(ctx, query, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var attachments []*models.Attachment
	for rows.Next() {
		attachment := &models.Attachment{}
		err := rows.Scan(
			&attachment.ID,
			&attachment.PostID,
			&attachment.Photo,
			&attachment.CreatedAt,
			&attachment.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, attachment)
	}

	return attachments, rows.Err()
}

// GetAttachmentsByPostIDs fetches attachments for multiple posts in one query.
// Returns a map keyed by post_id; posts with no attachments are absent from the map.
func (r *postRepository) GetAttachmentsByPostIDs(ctx context.Context, postIDs []string) (map[string][]*models.Attachment, error) {
	if len(postIDs) == 0 {
		return map[string][]*models.Attachment{}, nil
	}

	query := `
		SELECT id, post_id, photo, created_at, updated_at
		FROM attachments
		WHERE post_id = ANY($1) AND deleted_at IS NULL
		ORDER BY post_id, created_at ASC
	`

	rows, err := r.db.Pool.Query(ctx, query, postIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string][]*models.Attachment, len(postIDs))
	for rows.Next() {
		att := &models.Attachment{}
		if err := rows.Scan(&att.ID, &att.PostID, &att.Photo, &att.CreatedAt, &att.UpdatedAt); err != nil {
			return nil, err
		}
		out[att.PostID] = append(out[att.PostID], att)
	}

	return out, rows.Err()
}

// DeleteAttachment soft deletes an attachment
func (r *postRepository) DeleteAttachment(ctx context.Context, attachmentID string) error {
	query := `
		UPDATE attachments
		SET deleted_at = $2
		WHERE id = $1 AND deleted_at IS NULL
	`

	_, err := r.db.Pool.Exec(ctx, query, attachmentID, time.Now())
	return err
}

// DeleteAttachmentForPost soft deletes an attachment only if it belongs to the given post.
func (r *postRepository) DeleteAttachmentForPost(ctx context.Context, postID, attachmentID string) error {
	query := `UPDATE attachments SET deleted_at = $3 WHERE id = $1 AND post_id = $2 AND deleted_at IS NULL`
	_, err := r.db.Pool.Exec(ctx, query, attachmentID, postID, time.Now())
	return err
}

// LikePost likes a post (idempotent)
func (r *postRepository) LikePost(ctx context.Context, userID, postID string) error {
	query := `
		INSERT INTO post_likes (id, user_id, post_id, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, post_id) DO NOTHING
	`

	_, err := r.db.Pool.Exec(ctx, query,
		uuid.New().String(),
		userID,
		postID,
		time.Now(),
	)

	return err
}

// UnlikePost unlikes a post
func (r *postRepository) UnlikePost(ctx context.Context, userID, postID string) error {
	query := `
		DELETE FROM post_likes
		WHERE user_id = $1 AND post_id = $2
	`

	_, err := r.db.Pool.Exec(ctx, query, userID, postID)
	return err
}

// IsLikedByUser checks if a post is liked by a user
func (r *postRepository) IsLikedByUser(ctx context.Context, userID, postID string) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM post_likes
			WHERE user_id = $1 AND post_id = $2
		)
	`

	var exists bool
	err := r.db.Pool.QueryRow(ctx, query, userID, postID).Scan(&exists)
	return exists, err
}

// GetPostLikes gets all likes for a post
func (r *postRepository) GetPostLikes(ctx context.Context, postID string, limit, offset int) ([]*models.PostLike, error) {
	query := `
		SELECT id, user_id, post_id, created_at
		FROM post_likes
		WHERE post_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.Pool.Query(ctx, query, postID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var likes []*models.PostLike
	for rows.Next() {
		like := &models.PostLike{}
		err := rows.Scan(&like.ID, &like.UserID, &like.PostID, &like.CreatedAt)
		if err != nil {
			return nil, err
		}
		likes = append(likes, like)
	}

	return likes, rows.Err()
}

// GetPostLikers returns the profiles of users who liked a post (newest first),
// including whether the viewer follows each.
func (r *postRepository) GetPostLikers(ctx context.Context, postID, viewerID string, limit, offset int) ([]*models.PostLikerResponse, error) {
	query := `
		SELECT pr.id, pr.first_name, pr.last_name, pr.avatar, pr.avatar_color, pr.province,
			EXISTS(
				SELECT 1 FROM user_follows f
				WHERE f.follower_id = $2 AND f.following_id = pr.id
			) AS is_following,
			EXISTS(
				SELECT 1 FROM user_follows f
				WHERE f.follower_id = pr.id AND f.following_id = $2
			) AS follows_me
		FROM post_likes pl
		JOIN profiles pr ON pr.id = pl.user_id
		WHERE pl.post_id = $1 AND pr.deleted_at IS NULL
		ORDER BY pl.created_at DESC
		LIMIT $3 OFFSET $4
	`

	rows, err := r.db.Pool.Query(ctx, query, postID, viewerID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	likers := make([]*models.PostLikerResponse, 0, limit)
	for rows.Next() {
		l := &models.PostLikerResponse{}
		if err := rows.Scan(
			&l.UserID, &l.FirstName, &l.LastName, &l.Avatar, &l.AvatarColor, &l.Province,
			&l.IsFollowing, &l.FollowsMe,
		); err != nil {
			return nil, err
		}
		likers = append(likers, l)
	}
	return likers, rows.Err()
}

// CountPostLikes returns the total number of likes on a post.
func (r *postRepository) CountPostLikes(ctx context.Context, postID string) (int, error) {
	var n int
	err := r.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM post_likes WHERE post_id = $1`, postID).Scan(&n)
	return n, err
}

// CountPostViews returns the total number of unique viewers of a post.
func (r *postRepository) CountPostViews(ctx context.Context, postID string) (int, error) {
	var n int
	err := r.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM post_views WHERE post_id = $1`, postID).Scan(&n)
	return n, err
}

// RecordPostView records a unique viewer for a post (idempotent per user).
// The post's own author is never counted (matches Instagram — owners don't
// inflate their own reach).
func (r *postRepository) RecordPostView(ctx context.Context, userID, postID string) error {
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO post_views (id, user_id, post_id, created_at)
		SELECT $1, $2, $3, $4
		WHERE NOT EXISTS (
			SELECT 1 FROM posts p WHERE p.id = $3 AND p.user_id = $2
		)
		ON CONFLICT (user_id, post_id) DO NOTHING
	`, uuid.New().String(), userID, postID, time.Now())
	return err
}

// BookmarkPost bookmarks a post (idempotent)
func (r *postRepository) BookmarkPost(ctx context.Context, userID, postID string) error {
	query := `
		INSERT INTO post_bookmarks (id, user_id, post_id, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, post_id) DO NOTHING
	`

	_, err := r.db.Pool.Exec(ctx, query,
		uuid.New().String(),
		userID,
		postID,
		time.Now(),
	)

	return err
}

// GetBookmarkerIDs returns the ids of users who bookmarked the post.
func (r *postRepository) GetBookmarkerIDs(ctx context.Context, postID string) ([]string, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT user_id FROM post_bookmarks WHERE post_id = $1`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// UnbookmarkPost removes a bookmark
func (r *postRepository) UnbookmarkPost(ctx context.Context, userID, postID string) error {
	query := `
		DELETE FROM post_bookmarks
		WHERE user_id = $1 AND post_id = $2
	`

	_, err := r.db.Pool.Exec(ctx, query, userID, postID)
	return err
}

// IsBookmarkedByUser checks if a post is bookmarked by a user
func (r *postRepository) IsBookmarkedByUser(ctx context.Context, userID, postID string) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM post_bookmarks
			WHERE user_id = $1 AND post_id = $2
		)
	`

	var exists bool
	err := r.db.Pool.QueryRow(ctx, query, userID, postID).Scan(&exists)
	return exists, err
}

// GetUserBookmarks gets all bookmarked posts for a user
func (r *postRepository) GetUserBookmarks(ctx context.Context, userID string, limit, offset int) ([]*models.Post, error) {
	query := `
		SELECT
			p.id, p.user_id, p.business_id, p.original_post_id, p.category_id,
			p.title, p.description, p.type, p.status, p.visibility,
			p.currency, p.price, p.discount, p.free, p.sold, p.is_promoted, p.country_code, p.contact_no, p.is_location,
			p.start_date, p.start_time, p.end_date, p.end_time, p.event_state, p.interested_count, p.going_count, p.expired_at,
			ST_X(p.address_location::geometry)::double precision, ST_Y(p.address_location::geometry)::double precision, ST_X(p.user_location::geometry)::double precision, ST_Y(p.user_location::geometry)::double precision,
			p.country, p.province, p.district, p.neighborhood,
			p.total_comments, p.total_likes, p.total_shares,
			p.created_at, p.updated_at, p.deleted_at
		FROM posts p
		INNER JOIN post_bookmarks pb ON p.id = pb.post_id
		WHERE pb.user_id = $1 AND p.deleted_at IS NULL
		  AND can_view_post_audience(p.visibility, p.user_id, $1)
		  AND post_owner_is_active(p.user_id, p.business_id)
		ORDER BY pb.created_at DESC
		LIMIT $2 OFFSET $3
	`

	return r.queryPosts(ctx, query, userID, limit, offset)
}

// GetUserEventPosts gets EVENT posts that the user is going to or interested in
func (r *postRepository) GetUserEventPosts(ctx context.Context, userID string, eventState models.EventInterestState, limit, offset int) ([]*models.Post, error) {
	query := `
		SELECT
			p.id, p.user_id, p.business_id, p.original_post_id, p.category_id,
			p.title, p.description, p.type, p.status, p.visibility,
			p.currency, p.price, p.discount, p.free, p.sold, p.is_promoted, p.country_code, p.contact_no, p.is_location,
			p.start_date, p.start_time, p.end_date, p.end_time, p.event_state, p.interested_count, p.going_count, p.expired_at,
			ST_X(p.address_location::geometry)::double precision, ST_Y(p.address_location::geometry)::double precision, ST_X(p.user_location::geometry)::double precision, ST_Y(p.user_location::geometry)::double precision,
			p.country, p.province, p.district, p.neighborhood,
			p.total_comments, p.total_likes, p.total_shares,
			p.created_at, p.updated_at, p.deleted_at
		FROM posts p
		INNER JOIN event_interests ei ON p.id = ei.post_id
		WHERE ei.user_id = $1 AND ei.event_state = $2 AND p.deleted_at IS NULL AND p.type = $3
		  AND can_view_post_audience(p.visibility, p.user_id, $1)
		  AND post_owner_is_active(p.user_id, p.business_id)
		ORDER BY ei.updated_at DESC
		LIMIT $4 OFFSET $5
	`
	return r.queryPosts(ctx, query, userID, string(eventState), string(models.PostTypeEvent), limit, offset)
}

// SharePost creates a share record
func (r *postRepository) SharePost(ctx context.Context, share *models.PostShare) error {
	query := `
		INSERT INTO post_shares (id, user_id, original_post_id, shared_post_id, share_text, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`

	_, err := r.db.Pool.Exec(ctx, query,
		share.ID,
		share.UserID,
		share.OriginalPostID,
		share.SharedPostID,
		share.ShareText,
		share.CreatedAt,
	)

	return err
}

// GetPostShares gets all shares for a post
func (r *postRepository) GetPostShares(ctx context.Context, postID string, limit, offset int) ([]*models.PostShare, error) {
	query := `
		SELECT id, user_id, original_post_id, shared_post_id, share_text, created_at
		FROM post_shares
		WHERE original_post_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.Pool.Query(ctx, query, postID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var shares []*models.PostShare
	for rows.Next() {
		share := &models.PostShare{}
		err := rows.Scan(
			&share.ID,
			&share.UserID,
			&share.OriginalPostID,
			&share.SharedPostID,
			&share.ShareText,
			&share.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		shares = append(shares, share)
	}

	return shares, rows.Err()
}

// GetFeed gets posts based on filter criteria
func (r *postRepository) GetFeed(ctx context.Context, filter *models.FeedFilter) ([]*models.Post, error) {
	queryBuilder := strings.Builder{}
	queryBuilder.WriteString(`
		SELECT
			id, user_id, business_id, original_post_id, category_id,
			title, description, type, status, visibility,
			currency, price, discount, free, sold, is_promoted, country_code, contact_no, is_location,
			start_date, start_time, end_date, end_time, event_state, interested_count, going_count, expired_at,
			` + locationSelectFragment + `,
			country, province, district, neighborhood,
			total_comments, total_likes, total_shares,
			created_at, updated_at, deleted_at
		FROM posts
		WHERE deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
	`)

	if !filter.IncludeInactive {
		queryBuilder.WriteString(" AND status = true")
	}

	if filter.Expired != nil {
		if *filter.Expired {
			queryBuilder.WriteString(" AND expired_at IS NOT NULL AND expired_at <= NOW()")
		} else {
			queryBuilder.WriteString(" AND (expired_at IS NULL OR expired_at > NOW())")
		}
	}

	args := []interface{}{}
	argCount := 1

	// Apply filters
	if filter.Type != nil {
		fmt.Fprintf(&queryBuilder, " AND type = $%d", argCount)
		args = append(args, string(*filter.Type))
		argCount++
	}

	if filter.UserID != nil {
		fmt.Fprintf(&queryBuilder, " AND user_id = $%d", argCount)
		args = append(args, *filter.UserID)
		argCount++
	}

	// Bidirectional block filter — hide authors the viewer blocked AND any
	// author who blocked the viewer. Apple UGC compliance.
	if filter.ViewerID != "" {
		fmt.Fprintf(&queryBuilder, " AND can_view_post_audience(visibility, user_id, $%d::uuid)", argCount)
		fmt.Fprintf(&queryBuilder, ` AND user_id NOT IN (
			SELECT blocked_id FROM user_blocks WHERE blocker_id = $%d
			UNION
			SELECT blocker_id FROM user_blocks WHERE blocked_id = $%d
		)`, argCount, argCount)
		args = append(args, filter.ViewerID)
		argCount++

		// Shadowban filter — exclude shadowbanned authors UNLESS the
		// viewer is the author themselves. Author keeps seeing their
		// own posts so they don't suspect the action and just rotate
		// to a fresh account.
		fmt.Fprintf(&queryBuilder, ` AND NOT EXISTS (
			SELECT 1 FROM users u
			WHERE u.id = posts.user_id
			  AND u.shadowbanned_at IS NOT NULL
			  AND u.id <> $%d
		)`, argCount)
		args = append(args, filter.ViewerID)
		argCount++
	} else {
		queryBuilder.WriteString(" AND can_view_post_audience(visibility, user_id, NULL)")
		// Anonymous / public feed: hide all shadowbanned authors.
		queryBuilder.WriteString(` AND NOT EXISTS (
			SELECT 1 FROM users u
			WHERE u.id = posts.user_id AND u.shadowbanned_at IS NOT NULL
		)`)
	}

	if filter.BusinessID != nil {
		fmt.Fprintf(&queryBuilder, " AND business_id = $%d", argCount)
		args = append(args, *filter.BusinessID)
		argCount++
	} else if filter.OnlyBusiness {
		// Home "business & service updates" feed: only business-authored posts.
		queryBuilder.WriteString(" AND business_id IS NOT NULL")
	}

	if filter.CategoryID != nil {
		fmt.Fprintf(&queryBuilder, " AND category_id = $%d", argCount)
		args = append(args, *filter.CategoryID)
		argCount++
	}

	if filter.Province != nil {
		// Filter by author's province (profiles.province); post-level province is often null for FEED/EVENT/PULL
		fmt.Fprintf(&queryBuilder, " AND EXISTS (SELECT 1 FROM profiles pr WHERE pr.id = posts.user_id AND pr.province = $%d)", argCount)
		args = append(args, *filter.Province)
		argCount++
	}

	if filter.IsFree != nil && *filter.IsFree {
		queryBuilder.WriteString(" AND free = true")
	}

	if filter.HasDiscount != nil && *filter.HasDiscount {
		queryBuilder.WriteString(" AND discount IS NOT NULL AND discount > 0")
	}

	if filter.Search != nil && *filter.Search != "" {
		searchPattern := "%" + EscapeLike(*filter.Search) + "%"
		fmt.Fprintf(&queryBuilder, ` AND (title ILIKE $%d ESCAPE '\' OR description ILIKE $%d ESCAPE '\' OR EXISTS (SELECT 1 FROM sell_categories sc WHERE sc.id = posts.category_id AND sc.name ILIKE $%d ESCAPE '\'))`,
			argCount, argCount+1, argCount+2)
		args = append(args, searchPattern, searchPattern, searchPattern)
		argCount += 3
	}

	if filter.Sold != nil {
		fmt.Fprintf(&queryBuilder, " AND sold = $%d", argCount)
		args = append(args, *filter.Sold)
		argCount++
	} else {
		// Exclude SELL posts marked as sold from feed and listings (they appear only in "my posts" with sold=true)
		queryBuilder.WriteString(" AND (type != 'SELL' OR sold = false)")
	}

	// Home feed suppression: hide SELL posts unless explicitly requested
	// by Type=SELL or unless they are paid/promoted listings. Keeps the
	// marketplace from drowning out social posts in the home feed.
	if filter.HideUnpromotedSell && (filter.Type == nil || *filter.Type != models.PostTypeSell) {
		queryBuilder.WriteString(" AND (type != 'SELL' OR is_promoted = true)")
	}

	// Location-based filtering (radius search)
	var locationSearchActive bool
	if filter.Latitude != nil && filter.Longitude != nil && filter.RadiusKm != nil {
		// PostGIS radius search: ST_DWithin expects geography and distance in meters
		fmt.Fprintf(&queryBuilder, `
			AND ST_DWithin(
				address_location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography,
				$%d
			)
		`, argCount, argCount+1, argCount+2)
		args = append(args, *filter.Longitude, *filter.Latitude, *filter.RadiusKm*1000) // Convert km to meters
		argCount += 3
		locationSearchActive = true
	}

	// Cursor-based pagination: when a cursor is provided, filter out older posts
	// instead of using OFFSET (which degrades linearly with page depth).
	if filter.Cursor != nil && filter.SortBy != "trending" && filter.SortBy != "nearby" {
		if filter.CursorID == "" {
			fmt.Fprintf(&queryBuilder, " AND created_at < $%d", argCount)
			args = append(args, *filter.Cursor)
			argCount++
		} else {
			fmt.Fprintf(&queryBuilder, " AND (created_at, id) < ($%d, $%d::uuid)", argCount, argCount+1)
			args = append(args, *filter.Cursor, filter.CursorID)
			argCount += 2
		}
	}

	// Sorting
	switch filter.SortBy {
	case "trending":
		// Trending score = (likes * 2 + comments * 3 + shares * 5) / age_hours^1.5
		queryBuilder.WriteString(`
			ORDER BY ((total_likes * 2 + total_comments * 3 + total_shares * 5) /
			POWER(EXTRACT(EPOCH FROM (NOW() - created_at)) / 3600 + 1, 1.5)) DESC
		`)
	case "nearby":
		// Distance-based sorting when location is provided
		if locationSearchActive && filter.Latitude != nil && filter.Longitude != nil {
			// Sort by distance (nearest first)
			fmt.Fprintf(&queryBuilder, `
				ORDER BY ST_Distance(
					address_location::geography,
					ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography
				) ASC, created_at DESC, id DESC
			`, argCount, argCount+1)
			args = append(args, *filter.Longitude, *filter.Latitude)
			argCount += 2
		} else {
			// Fallback to recent if no location provided
			queryBuilder.WriteString(" ORDER BY created_at DESC, id DESC")
		}
	default: // recent
		queryBuilder.WriteString(" ORDER BY created_at DESC, id DESC")
	}

	// Use LIMIT only (cursor replaces OFFSET for default/recent sorting)
	if filter.Cursor != nil && filter.SortBy != "trending" && filter.SortBy != "nearby" {
		fmt.Fprintf(&queryBuilder, " LIMIT $%d", argCount)
		args = append(args, filter.Limit)
	} else {
		fmt.Fprintf(&queryBuilder, " LIMIT $%d OFFSET $%d", argCount, argCount+1)
		args = append(args, filter.Limit, filter.Offset)
	}

	return r.queryPosts(ctx, queryBuilder.String(), args...)
}

// CountFeed counts total posts matching the filter (without pagination)
func (r *postRepository) CountFeed(ctx context.Context, filter *models.FeedFilter) (int64, error) {
	queryBuilder := strings.Builder{}
	queryBuilder.WriteString(`
		SELECT COUNT(*)
		FROM posts
		WHERE deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
	`)
	if !filter.IncludeInactive {
		queryBuilder.WriteString(" AND status = true")
	}

	if filter.Expired != nil {
		if *filter.Expired {
			queryBuilder.WriteString(" AND expired_at IS NOT NULL AND expired_at <= NOW()")
		} else {
			queryBuilder.WriteString(" AND (expired_at IS NULL OR expired_at > NOW())")
		}
	}

	args := []interface{}{}
	argCount := 1

	// Apply same filters as GetFeed
	if filter.Type != nil {
		fmt.Fprintf(&queryBuilder, " AND type = $%d", argCount)
		args = append(args, string(*filter.Type))
		argCount++
	}

	if filter.UserID != nil {
		fmt.Fprintf(&queryBuilder, " AND user_id = $%d", argCount)
		args = append(args, *filter.UserID)
		argCount++
	}

	// Bidirectional block filter — hide authors the viewer blocked AND any
	// author who blocked the viewer. Apple UGC compliance.
	if filter.ViewerID != "" {
		fmt.Fprintf(&queryBuilder, " AND can_view_post_audience(visibility, user_id, $%d::uuid)", argCount)
		fmt.Fprintf(&queryBuilder, ` AND user_id NOT IN (
			SELECT blocked_id FROM user_blocks WHERE blocker_id = $%d
			UNION
			SELECT blocker_id FROM user_blocks WHERE blocked_id = $%d
		)`, argCount, argCount)
		args = append(args, filter.ViewerID)
		argCount++

		// Shadowban filter — exclude shadowbanned authors UNLESS the
		// viewer is the author themselves. Author keeps seeing their
		// own posts so they don't suspect the action and just rotate
		// to a fresh account.
		fmt.Fprintf(&queryBuilder, ` AND NOT EXISTS (
			SELECT 1 FROM users u
			WHERE u.id = posts.user_id
			  AND u.shadowbanned_at IS NOT NULL
			  AND u.id <> $%d
		)`, argCount)
		args = append(args, filter.ViewerID)
		argCount++
	} else {
		queryBuilder.WriteString(" AND can_view_post_audience(visibility, user_id, NULL)")
		// Anonymous / public feed: hide all shadowbanned authors.
		queryBuilder.WriteString(` AND NOT EXISTS (
			SELECT 1 FROM users u
			WHERE u.id = posts.user_id AND u.shadowbanned_at IS NOT NULL
		)`)
	}

	if filter.BusinessID != nil {
		fmt.Fprintf(&queryBuilder, " AND business_id = $%d", argCount)
		args = append(args, *filter.BusinessID)
		argCount++
	} else if filter.OnlyBusiness {
		// Home "business & service updates" feed: only business-authored posts.
		queryBuilder.WriteString(" AND business_id IS NOT NULL")
	}

	if filter.CategoryID != nil {
		fmt.Fprintf(&queryBuilder, " AND category_id = $%d", argCount)
		args = append(args, *filter.CategoryID)
		argCount++
	}

	if filter.Province != nil {
		// Filter by author's province (profiles.province); post-level province is often null for FEED/EVENT/PULL
		fmt.Fprintf(&queryBuilder, " AND EXISTS (SELECT 1 FROM profiles pr WHERE pr.id = posts.user_id AND pr.province = $%d)", argCount)
		args = append(args, *filter.Province)
		argCount++
	}

	if filter.IsFree != nil && *filter.IsFree {
		queryBuilder.WriteString(" AND free = true")
	}

	if filter.HasDiscount != nil && *filter.HasDiscount {
		queryBuilder.WriteString(" AND discount IS NOT NULL AND discount > 0")
	}

	if filter.Search != nil && *filter.Search != "" {
		searchPattern := "%" + EscapeLike(*filter.Search) + "%"
		fmt.Fprintf(&queryBuilder, ` AND (title ILIKE $%d ESCAPE '\' OR description ILIKE $%d ESCAPE '\' OR EXISTS (SELECT 1 FROM sell_categories sc WHERE sc.id = posts.category_id AND sc.name ILIKE $%d ESCAPE '\'))`,
			argCount, argCount+1, argCount+2)
		args = append(args, searchPattern, searchPattern, searchPattern)
		argCount += 3
	}

	if filter.Sold != nil {
		fmt.Fprintf(&queryBuilder, " AND sold = $%d", argCount)
		args = append(args, *filter.Sold)
		argCount++
	} else {
		queryBuilder.WriteString(" AND (type != 'SELL' OR sold = false)")
	}

	// Mirror of HideUnpromotedSell from GetFeed so total counts match.
	if filter.HideUnpromotedSell && (filter.Type == nil || *filter.Type != models.PostTypeSell) {
		queryBuilder.WriteString(" AND (type != 'SELL' OR is_promoted = true)")
	}

	// Location-based filtering (radius search)
	if filter.Latitude != nil && filter.Longitude != nil && filter.RadiusKm != nil {
		fmt.Fprintf(&queryBuilder, `
			AND ST_DWithin(
				address_location::geography,
				ST_SetSRID(ST_MakePoint($%d, $%d), 4326)::geography,
				$%d
			)
		`, argCount, argCount+1, argCount+2)
		args = append(args, *filter.Longitude, *filter.Latitude, *filter.RadiusKm*1000)
	}

	var count int64
	err := r.db.Pool.QueryRow(ctx, queryBuilder.String(), args...).Scan(&count)
	if err != nil {
		return 0, err
	}

	return count, nil
}

// GetUserPosts gets all posts by a user
func (r *postRepository) GetUserPosts(ctx context.Context, userID string, limit, offset int) ([]*models.Post, error) {
	query := `
		SELECT
			id, user_id, business_id, original_post_id, category_id,
			title, description, type, status, visibility,
			currency, price, discount, free, sold, is_promoted, country_code, contact_no, is_location,
			start_date, start_time, end_date, end_time, event_state, interested_count, going_count, expired_at,
			` + locationSelectFragment + `,
			country, province, district, neighborhood,
			total_comments, total_likes, total_shares,
			created_at, updated_at, deleted_at
		FROM posts
		WHERE user_id = $1 AND deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`

	return r.queryPosts(ctx, query, userID, limit, offset)
}

// GetBusinessPosts gets all posts by a business
func (r *postRepository) GetBusinessPosts(ctx context.Context, businessID string, limit, offset int) ([]*models.Post, error) {
	query := `
		SELECT
			id, user_id, business_id, original_post_id, category_id,
			title, description, type, status, visibility,
			currency, price, discount, free, sold, is_promoted, country_code, contact_no, is_location,
			start_date, start_time, end_date, end_time, event_state, interested_count, going_count, expired_at,
			` + locationSelectFragment + `,
			country, province, district, neighborhood,
			total_comments, total_likes, total_shares,
			created_at, updated_at, deleted_at
		FROM posts
		WHERE business_id = $1 AND deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`

	return r.queryPosts(ctx, query, businessID, limit, offset)
}

// GetEngagementStatus gets like and bookmark status for a post
func (r *postRepository) GetEngagementStatus(ctx context.Context, userID, postID string) (liked, bookmarked bool, err error) {
	query := `
		SELECT
			EXISTS(SELECT 1 FROM post_likes WHERE user_id = $1 AND post_id = $2) AS liked,
			EXISTS(SELECT 1 FROM post_bookmarks WHERE user_id = $1 AND post_id = $2) AS bookmarked
	`

	err = r.db.Pool.QueryRow(ctx, query, userID, postID).Scan(&liked, &bookmarked)
	return
}

// GetEngagementStatusBatch fetches like/bookmark status for many posts in one
// round trip. Returns two sets keyed by post_id. Either set may be empty.
func (r *postRepository) GetEngagementStatusBatch(ctx context.Context, userID string, postIDs []string) (map[string]struct{}, map[string]struct{}, error) {
	liked := make(map[string]struct{})
	bookmarked := make(map[string]struct{})
	if userID == "" || len(postIDs) == 0 {
		return liked, bookmarked, nil
	}

	query := `
		SELECT 'l' AS kind, post_id FROM post_likes WHERE user_id = $1 AND post_id = ANY($2)
		UNION ALL
		SELECT 'b' AS kind, post_id FROM post_bookmarks WHERE user_id = $1 AND post_id = ANY($2)
	`

	rows, err := r.db.Pool.Query(ctx, query, userID, postIDs)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var kind, postID string
		if err := rows.Scan(&kind, &postID); err != nil {
			return nil, nil, err
		}
		if kind == "l" {
			liked[postID] = struct{}{}
		} else {
			bookmarked[postID] = struct{}{}
		}
	}

	return liked, bookmarked, rows.Err()
}

// CountPostsByUser counts the number of posts by a user
func (r *postRepository) CountPostsByUser(ctx context.Context, userID string) (int, error) {
	query := `
		SELECT COUNT(*) FROM posts
		WHERE user_id = $1 AND deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
	`

	var count int
	err := r.db.Pool.QueryRow(ctx, query, userID).Scan(&count)
	return count, err
}

// ListExpiredSellPostsNeedingNotification returns SELL posts that are expired (not sold, expired_at <= asOf)
// and have not yet had a SELL_EXPIRED notification created.
func (r *postRepository) ListExpiredSellPostsNeedingNotification(ctx context.Context, asOf time.Time) ([]*models.Post, error) {
	query := `
		SELECT
			p.id, p.user_id, p.business_id, p.original_post_id, p.category_id,
			p.title, p.description, p.type, p.status, p.visibility,
			p.currency, p.price, p.discount, p.free, p.sold, p.is_promoted, p.country_code, p.contact_no, p.is_location,
			p.start_date, p.start_time, p.end_date, p.end_time, p.event_state, p.interested_count, p.going_count, p.expired_at,
			` + locationSelectFragment + `,
			p.country, p.province, p.district, p.neighborhood,
			p.total_comments, p.total_likes, p.total_shares,
			p.created_at, p.updated_at, p.deleted_at
		FROM posts p
		WHERE p.type = 'SELL'
		  AND p.sold = false
		  AND p.deleted_at IS NULL
		  AND p.expired_at IS NOT NULL
		  AND p.expired_at <= $1
		  AND p.user_id IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM notifications n
			WHERE n.user_id = p.user_id
			  AND n.type = 'SELL_EXPIRED'
			  AND n.data->>'post_id' = p.id::text
			  AND n.created_at >= p.expired_at - interval '2 days'
		  )
		ORDER BY p.expired_at ASC
	`
	rows, err := r.db.Pool.Query(ctx, query, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []*models.Post
	for rows.Next() {
		post := &models.Post{}
		var addrLng, addrLat, userLng, userLat pgtype.Float8
		err := rows.Scan(
			&post.ID, &post.UserID, &post.BusinessID, &post.OriginalPostID, &post.CategoryID,
			&post.Title, &post.Description, &post.Type, &post.Status, &post.Visibility,
			&post.Currency, &post.Price, &post.Discount, &post.Free, &post.Sold, &post.IsPromoted, &post.CountryCode, &post.ContactNo, &post.IsLocation,
			&post.StartDate, &post.StartTime, &post.EndDate, &post.EndTime, &post.EventState, &post.InterestedCount, &post.GoingCount, &post.ExpiredAt,
			&addrLng, &addrLat, &userLng, &userLat,
			&post.Country, &post.Province, &post.District, &post.Neighborhood,
			&post.TotalComments, &post.TotalLikes, &post.TotalShares,
			&post.CreatedAt, &post.UpdatedAt, &post.DeletedAt,
		)
		if err != nil {
			return nil, err
		}
		scanPostLocations(float8ToFloat64(addrLng), float8ToFloat64(addrLat), float8ToFloat64(userLng), float8ToFloat64(userLat), post)
		posts = append(posts, post)
	}
	return posts, rows.Err()
}

// MarkSellPostsExpired sets status = false for the given post IDs so they are hidden from feeds.
func (r *postRepository) MarkSellPostsExpired(ctx context.Context, postIDs []string) error {
	if len(postIDs) == 0 {
		return nil
	}
	query := `UPDATE posts SET status = false, updated_at = NOW() WHERE id = ANY($1)`
	_, err := r.db.Pool.Exec(ctx, query, postIDs)
	return err
}

// ReactivateSellPost sets status=true, sold=false, and resets expired_at to now+30 days.
func (r *postRepository) ReactivateSellPost(ctx context.Context, postID string) error {
	query := `
		UPDATE posts
		SET status = true, sold = false, sold_at = NULL, expired_at = NOW() + INTERVAL '30 days', updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`
	_, err := r.db.Pool.Exec(ctx, query, postID)
	return err
}

// GetPostsByIDs fetches multiple posts by their IDs in a single query.
// Used by the fanout feed to hydrate post IDs returned from user_feeds.
func (r *postRepository) GetPostsByIDs(ctx context.Context, ids []string) ([]*models.Post, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query := `
		SELECT id, user_id, business_id, original_post_id, category_id,
		       title, description, type, status, visibility,
		       currency, price, discount, free, sold, is_promoted, country_code, contact_no, is_location,
		       start_date, start_time, end_date, end_time, event_state, interested_count, going_count, expired_at,
		       ` + locationSelectFragment + `,
		       country, province, district, neighborhood,
		       total_comments, total_likes, total_shares,
		       created_at, updated_at, deleted_at
		FROM posts
		WHERE id = ANY($1) AND deleted_at IS NULL AND status = true
		  AND post_owner_is_active(user_id, business_id)`
	return r.queryPosts(ctx, query, ids)
}

// queryPosts is a helper function to query posts.
//
// Reads route through DB.Reader() so the optional read replica picks up
// feed traffic when configured. Falls back to the writer pool when no
// replica is available (see pkg/database.DB.Reader).
func (r *postRepository) queryPosts(ctx context.Context, query string, args ...interface{}) ([]*models.Post, error) {
	rows, err := r.db.Reader().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []*models.Post
	for rows.Next() {
		post := &models.Post{}
		var addrLng, addrLat, userLng, userLat pgtype.Float8
		err := rows.Scan(
			&post.ID, &post.UserID, &post.BusinessID, &post.OriginalPostID, &post.CategoryID,
			&post.Title, &post.Description, &post.Type, &post.Status, &post.Visibility,
			&post.Currency, &post.Price, &post.Discount, &post.Free, &post.Sold, &post.IsPromoted, &post.CountryCode, &post.ContactNo, &post.IsLocation,
			&post.StartDate, &post.StartTime, &post.EndDate, &post.EndTime, &post.EventState, &post.InterestedCount, &post.GoingCount, &post.ExpiredAt,
			&addrLng, &addrLat, &userLng, &userLat,
			&post.Country, &post.Province, &post.District, &post.Neighborhood,
			&post.TotalComments, &post.TotalLikes, &post.TotalShares,
			&post.CreatedAt, &post.UpdatedAt, &post.DeletedAt,
		)
		if err != nil {
			return nil, err
		}
		scanPostLocations(float8ToFloat64(addrLng), float8ToFloat64(addrLat), float8ToFloat64(userLng), float8ToFloat64(userLat), post)
		posts = append(posts, post)
	}

	return posts, rows.Err()
}
