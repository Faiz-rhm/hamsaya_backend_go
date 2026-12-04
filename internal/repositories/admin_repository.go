package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/database"
	"go.uber.org/zap"
)

// AdminRepository defines the interface for admin operations
type AdminRepository interface {
	GetDashboardStats(ctx context.Context) (*models.DashboardStats, error)
	GetUserAnalytics(ctx context.Context, period string) (*models.UserAnalytics, error)
	GetPostAnalytics(ctx context.Context, period string) (*models.PostAnalytics, error)
	GetEngagementAnalytics(ctx context.Context, period string) (*models.EngagementAnalytics, error)

	ListUsers(ctx context.Context, filter *models.AdminUserFilter) ([]*models.AdminUserResponse, int64, error)
	// GetUserProvinceCounts returns a per-province breakdown of users with
	// non-empty province set on their profile, ordered by descending count.
	GetUserProvinceCounts(ctx context.Context) ([]*models.AdminProvinceUserCount, error)
	// GetRevenueSummary aggregates the credit_transactions ledger for the
	// given period (24h, 7d, 30d, 90d, all). All currency math sits here so
	// the service layer just maps period strings.
	GetRevenueSummary(ctx context.Context, period string) (*models.AdminRevenueSummary, error)
	// GetTopContent returns posts ordered by the chosen engagement metric
	// within the period. Metric: likes | comments | shares. Period mirrors
	// GetRevenueSummary.
	GetTopContent(ctx context.Context, period, metric string, limit int) ([]*models.AdminTopContentItem, error)
	GetUserByID(ctx context.Context, userID string) (*models.AdminUserResponse, error)
	GetUserBio(ctx context.Context, userID string) (*string, error)
	GetUserPosts(ctx context.Context, userID string, limit int) ([]*models.AdminPostResponse, error)
	GetUserBusinesses(ctx context.Context, userID string) ([]*models.AdminBusinessResponse, error)
	SuspendUser(ctx context.Context, userID string, until time.Time) error
	UnsuspendUser(ctx context.Context, userID string) error
	UpdateUserRole(ctx context.Context, userID string, role models.UserRole) error
	DeleteUser(ctx context.Context, userID string) error

	ListPosts(ctx context.Context, filter *models.AdminPostFilter) ([]*models.AdminPostResponse, int64, error)
	GetPostByID(ctx context.Context, postID string) (*models.AdminPostDetailResponse, error)
	GetPostComments(ctx context.Context, postID string) ([]models.AdminPostCommentResponse, error)
	UpdatePostStatus(ctx context.Context, postID, status string) error
	UpdatePost(ctx context.Context, postID string, req *models.AdminUpdatePostRequest) error
	DeletePost(ctx context.Context, postID string) error

	ListComments(ctx context.Context, filter *models.AdminCommentFilter) ([]*models.AdminCommentResponse, int64, error)
	GetCommentByID(ctx context.Context, commentID string) (*models.AdminCommentDetailResponse, error)
	DeleteComment(ctx context.Context, commentID string) error
	RestoreComment(ctx context.Context, commentID string) error
	UpdateCommentContent(ctx context.Context, commentID, content string) error
	ResolveCommentReportsByCommentID(ctx context.Context, commentID string) error

	ListBusinesses(ctx context.Context, filter *models.AdminBusinessFilter) ([]*models.AdminBusinessResponse, int64, error)
	GetBusinessByID(ctx context.Context, businessID string) (*models.AdminBusinessDetailResponse, error)
	GetBusinessPosts(ctx context.Context, businessID string, limit int) ([]*models.AdminPostResponse, error)
	GetBusinessHours(ctx context.Context, businessID string) ([]models.AdminBusinessHour, error)
	GetBusinessCategories(ctx context.Context, businessID string) ([]string, error)
	GetBusinessGallery(ctx context.Context, businessID string) ([]models.AttachmentResponse, error)
	UpdateBusinessStatus(ctx context.Context, businessID, status string) error
	DeleteBusiness(ctx context.Context, businessID string) error

	ListPostReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminPostReportResponse, int64, error)
	GetPostReportByID(ctx context.Context, reportID string) (*models.AdminPostReportResponse, error)
	ListCommentReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminCommentReportResponse, int64, error)
	GetCommentReportByID(ctx context.Context, reportID string) (*models.AdminCommentReportResponse, error)
	ListUserReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminUserReportResponse, int64, error)
	GetUserReportByID(ctx context.Context, reportID string) (*models.AdminUserReportResponse, error)
	ListBusinessReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminBusinessReportResponse, int64, error)
	GetBusinessReportByID(ctx context.Context, reportID string) (*models.AdminBusinessReportResponse, error)
	UpdatePostReportStatus(ctx context.Context, reportID, status string) error
	UpdateCommentReportStatus(ctx context.Context, reportID, status string) error
	UpdateUserReportResolved(ctx context.Context, reportID string, resolved bool) error
	UpdateBusinessReportStatus(ctx context.Context, reportID, status string) error

	GetAllUserIDs(ctx context.Context) ([]string, error)
	GetUserIDsByProvince(ctx context.Context, province string) ([]string, error)
	GetUserIDsByProvinces(ctx context.Context, provinces []string) ([]string, error)
	ListBroadcastHistory(ctx context.Context, limit int) ([]*models.BroadcastHistoryItem, error)
	GetInboxCounts(ctx context.Context) (*models.AdminInboxCounts, error)

	ListFeedback(ctx context.Context, filter *models.AdminFeedbackFilter) ([]*models.AdminFeedbackResponse, int64, error)
	ResolveFeedback(ctx context.Context, feedbackID, adminID, status string, notes *string) error
	GetBusinessAnalytics(ctx context.Context, period string) (*models.BusinessAnalytics, error)

	// Audit logs
	CreateAuditLog(ctx context.Context, req *models.CreateAuditLogRequest) error
	ListAuditLogs(ctx context.Context, filter *models.AuditLogFilter) ([]*models.AuditLog, int64, error)

	// Admin invites
	CreateAdminInvite(ctx context.Context, email, token, role, invitedBy string, expiresAt time.Time) error
	ListAdminInvites(ctx context.Context) ([]*models.AdminInvite, error)
	RevokeAdminInvite(ctx context.Context, inviteID string) error
	GetAdminInviteByToken(ctx context.Context, token string) (*models.AdminInvite, error)
	UseAdminInvite(ctx context.Context, token string) error
	ListAdmins(ctx context.Context) ([]*models.AdminActiveUser, error)

	// IP bans
	CreateIPBan(ctx context.Context, ipAddress, bannedBy string, reason *string, expiresAt *time.Time) error
	ListIPBans(ctx context.Context, page, limit int) ([]*models.IPBan, int64, error)
	DeleteIPBan(ctx context.Context, banID string) error
	IsIPBanned(ctx context.Context, ipAddress string) (bool, error)

	// Device bans
	CreateDeviceBan(ctx context.Context, deviceID, bannedBy string, reason *string, expiresAt *time.Time) error
	ListDeviceBans(ctx context.Context, page, limit int) ([]*models.DeviceBan, int64, error)
	DeleteDeviceBan(ctx context.Context, banID string) error
	IsDeviceBanned(ctx context.Context, deviceID string) (bool, error)
}

type adminRepository struct {
	db     *database.DB
	logger *zap.SugaredLogger
}

// NewAdminRepository creates a new admin repository
func NewAdminRepository(db *database.DB) AdminRepository {
	return &adminRepository{
		db:     db,
		logger: utils.GetLogger(),
	}
}

func (r *adminRepository) GetDashboardStats(ctx context.Context) (*models.DashboardStats, error) {
	stats := &models.DashboardStats{}

	query := `
		SELECT 
			(SELECT COUNT(*) FROM users WHERE deleted_at IS NULL) as total_users,
			(SELECT COUNT(*) FROM users WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE) as new_users_today,
			(SELECT COUNT(*) FROM users WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '7 days') as new_users_week,
			(SELECT COUNT(*) FROM users WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '30 days') as new_users_month,
			(SELECT COUNT(*) FROM users WHERE deleted_at IS NULL AND locked_until IS NOT NULL AND locked_until > NOW()) as suspended_users,
			(SELECT COUNT(*) FROM posts WHERE deleted_at IS NULL) as total_posts,
			(SELECT COUNT(*) FROM posts WHERE deleted_at IS NULL AND type = 'FEED') as total_feed_posts,
			(SELECT COUNT(*) FROM posts WHERE deleted_at IS NULL AND type = 'EVENT') as total_event_posts,
			(SELECT COUNT(*) FROM posts WHERE deleted_at IS NULL AND type = 'SELL') as total_sell_posts,
			(SELECT COUNT(*) FROM posts WHERE deleted_at IS NULL AND type = 'PULL') as total_poll_posts,
			(SELECT COUNT(*) FROM business_profiles WHERE deleted_at IS NULL) as total_businesses,
			(SELECT COUNT(*) FROM business_profiles WHERE deleted_at IS NULL AND status = true) as active_businesses,
			(SELECT COUNT(*) FROM business_profiles WHERE deleted_at IS NULL AND status = false) as pending_businesses,
			(SELECT COUNT(*) FROM business_profiles WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '7 days') as new_businesses_week,
			(SELECT COUNT(*) FROM post_reports WHERE report_status = 'PENDING') + 
			(SELECT COUNT(*) FROM comment_reports WHERE report_status = 'PENDING') + 
			(SELECT COUNT(*) FROM user_reports WHERE resolved = false) + 
			(SELECT COUNT(*) FROM business_reports WHERE report_status = 'PENDING') as pending_reports,
			(SELECT COUNT(*) FROM post_reports WHERE report_status = 'RESOLVED') + 
			(SELECT COUNT(*) FROM comment_reports WHERE report_status = 'RESOLVED') + 
			(SELECT COUNT(*) FROM user_reports WHERE resolved = true) + 
			(SELECT COUNT(*) FROM business_reports WHERE report_status = 'RESOLVED') as resolved_reports,
			(SELECT COUNT(*) FROM post_comments WHERE deleted_at IS NULL) as total_comments,
			(SELECT COUNT(*) FROM post_likes) as total_likes
	`

	err := r.db.Pool.QueryRow(ctx, query).Scan(
		&stats.TotalUsers,
		&stats.NewUsersToday,
		&stats.NewUsersWeek,
		&stats.NewUsersMonth,
		&stats.SuspendedUsers,
		&stats.TotalPosts,
		&stats.TotalFeedPosts,
		&stats.TotalEventPosts,
		&stats.TotalSellPosts,
		&stats.TotalPollPosts,
		&stats.TotalBusinesses,
		&stats.ActiveBusinesses,
		&stats.PendingBusinesses,
		&stats.NewBusinessesWeek,
		&stats.PendingReports,
		&stats.ResolvedReports,
		&stats.TotalComments,
		&stats.TotalLikes,
	)

	if err != nil {
		r.logger.Errorw("Failed to get dashboard stats", "error", err)
		return nil, err
	}

	return stats, nil
}

func (r *adminRepository) GetUserAnalytics(ctx context.Context, period string) (*models.UserAnalytics, error) {
	analytics := &models.UserAnalytics{}

	interval := r.getPeriodInterval(period)

	growthQuery := fmt.Sprintf(`
		SELECT DATE(created_at) as date, COUNT(*) as count
		FROM users
		WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '%s'
		GROUP BY DATE(created_at)
		ORDER BY date
	`, interval)

	rows, err := r.db.Pool.Query(ctx, growthQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var data models.TimeSeriesData
		var date time.Time
		if err := rows.Scan(&date, &data.Count); err != nil {
			return nil, err
		}
		data.Date = date.Format("2006-01-02")
		analytics.GrowthData = append(analytics.GrowthData, data)
	}

	// "Active users" = users who actually USED the app in the period, not just
	// those who posted. Union of all engagement signals (posts, likes, comments,
	// messages) plus explicit logins, so browsers/likers/chatters are counted,
	// not only authors. Built once as a CTE and reused for the total + the
	// daily-active time series.
	activityCTE := fmt.Sprintf(`
		WITH activity AS (
			SELECT user_id AS uid, DATE(created_at) AS d FROM posts
				WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '%[1]s'
			UNION ALL
			SELECT user_id, DATE(created_at) FROM post_likes
				WHERE created_at >= CURRENT_DATE - INTERVAL '%[1]s'
			UNION ALL
			SELECT user_id, DATE(created_at) FROM post_comments
				WHERE created_at >= CURRENT_DATE - INTERVAL '%[1]s'
			UNION ALL
			SELECT sender_id, DATE(created_at) FROM messages
				WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '%[1]s'
			UNION ALL
			SELECT id, DATE(last_login_at) FROM users
				WHERE deleted_at IS NULL AND last_login_at >= CURRENT_DATE - INTERVAL '%[1]s'
		)`, interval)

	// Daily active users over the period.
	dauRows, err := r.db.Pool.Query(ctx, activityCTE+`
		SELECT d, COUNT(DISTINCT uid) FROM activity
		WHERE uid IS NOT NULL
		GROUP BY d ORDER BY d
	`)
	if err != nil {
		return nil, err
	}
	defer dauRows.Close()
	for dauRows.Next() {
		var data models.TimeSeriesData
		var date time.Time
		if err := dauRows.Scan(&date, &data.Count); err != nil {
			return nil, err
		}
		data.Date = date.Format("2006-01-02")
		analytics.ActiveUsersData = append(analytics.ActiveUsersData, data)
	}

	// Total users + distinct active users over the whole period.
	countQuery := activityCTE + `
		SELECT
			(SELECT COUNT(*) FROM users WHERE deleted_at IS NULL) AS total_users,
			(SELECT COUNT(DISTINCT uid) FROM activity WHERE uid IS NOT NULL) AS active_users
	`
	err = r.db.Pool.QueryRow(ctx, countQuery).Scan(&analytics.TotalUsers, &analytics.ActiveUsers)
	if err != nil {
		return nil, err
	}

	return analytics, nil
}

func (r *adminRepository) GetPostAnalytics(ctx context.Context, period string) (*models.PostAnalytics, error) {
	analytics := &models.PostAnalytics{}

	interval := r.getPeriodInterval(period)

	timeQuery := fmt.Sprintf(`
		SELECT DATE(created_at) as date, COUNT(*) as count
		FROM posts
		WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '%s'
		GROUP BY DATE(created_at)
		ORDER BY date
	`, interval)

	rows, err := r.db.Pool.Query(ctx, timeQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var data models.TimeSeriesData
		var date time.Time
		if err := rows.Scan(&date, &data.Count); err != nil {
			return nil, err
		}
		data.Date = date.Format("2006-01-02")
		analytics.PostsOverTime = append(analytics.PostsOverTime, data)
	}

	typeQuery := `
		SELECT type, COUNT(*) as count
		FROM posts
		WHERE deleted_at IS NULL
		GROUP BY type
	`

	typeRows, err := r.db.Pool.Query(ctx, typeQuery)
	if err != nil {
		return nil, err
	}
	defer typeRows.Close()

	for typeRows.Next() {
		var data models.PostTypeCount
		if err := typeRows.Scan(&data.Type, &data.Count); err != nil {
			return nil, err
		}
		analytics.PostsByType = append(analytics.PostsByType, data)
	}

	err = r.db.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM posts WHERE deleted_at IS NULL").Scan(&analytics.TotalPosts)
	if err != nil {
		return nil, err
	}

	return analytics, nil
}

func (r *adminRepository) GetEngagementAnalytics(ctx context.Context, period string) (*models.EngagementAnalytics, error) {
	analytics := &models.EngagementAnalytics{}

	interval := r.getPeriodInterval(period)

	likesQuery := fmt.Sprintf(`
		SELECT DATE(created_at) as date, COUNT(*) as count
		FROM post_likes
		WHERE created_at >= CURRENT_DATE - INTERVAL '%s'
		GROUP BY DATE(created_at)
		ORDER BY date
	`, interval)

	rows, err := r.db.Pool.Query(ctx, likesQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var data models.TimeSeriesData
		var date time.Time
		if err := rows.Scan(&date, &data.Count); err != nil {
			return nil, err
		}
		data.Date = date.Format("2006-01-02")
		analytics.LikesOverTime = append(analytics.LikesOverTime, data)
	}

	commentsQuery := fmt.Sprintf(`
		SELECT DATE(created_at) as date, COUNT(*) as count
		FROM post_comments
		WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '%s'
		GROUP BY DATE(created_at)
		ORDER BY date
	`, interval)

	commentRows, err := r.db.Pool.Query(ctx, commentsQuery)
	if err != nil {
		return nil, err
	}
	defer commentRows.Close()

	for commentRows.Next() {
		var data models.TimeSeriesData
		var date time.Time
		if err := commentRows.Scan(&date, &data.Count); err != nil {
			return nil, err
		}
		data.Date = date.Format("2006-01-02")
		analytics.CommentsOverTime = append(analytics.CommentsOverTime, data)
	}

	totalsQuery := `
		SELECT 
			(SELECT COUNT(*) FROM post_likes) as total_likes,
			(SELECT COUNT(*) FROM post_comments WHERE deleted_at IS NULL) as total_comments,
			(SELECT COUNT(*) FROM post_shares) as total_shares
	`
	err = r.db.Pool.QueryRow(ctx, totalsQuery).Scan(&analytics.TotalLikes, &analytics.TotalComments, &analytics.TotalShares)
	if err != nil {
		return nil, err
	}

	return analytics, nil
}

// GetUserProvinceCounts groups every profile by its province field and
// returns the size of each group. Rows with NULL or empty province are
// excluded so the result reflects users who actually picked a location.
// Used by the admin users tab to power the province filter dropdown and
// to surface a per-province total at the top of the list.
func (r *adminRepository) GetUserProvinceCounts(ctx context.Context) ([]*models.AdminProvinceUserCount, error) {
	const query = `
		SELECT province, COUNT(*) AS total
		FROM profiles
		WHERE province IS NOT NULL AND province <> ''
		GROUP BY province
		ORDER BY total DESC, province ASC
	`

	rows, err := r.db.Pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list province counts: %w", err)
	}
	defer rows.Close()

	out := make([]*models.AdminProvinceUserCount, 0, 32)
	for rows.Next() {
		c := &models.AdminProvinceUserCount{}
		if err := rows.Scan(&c.Province, &c.Total); err != nil {
			return nil, fmt.Errorf("failed to scan province count: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating province counts: %w", err)
	}
	return out, nil
}

// periodToInterval maps the admin period token to a SQL interval clause.
// Returns empty string for "all" so the caller can omit the time predicate.
func periodToInterval(period string) string {
	switch period {
	case "24h":
		return "1 day"
	case "7d":
		return "7 days"
	case "30d":
		return "30 days"
	case "90d":
		return "90 days"
	case "all":
		return ""
	default:
		return "30 days"
	}
}

func (r *adminRepository) GetRevenueSummary(ctx context.Context, period string) (*models.AdminRevenueSummary, error) {
	interval := periodToInterval(period)
	timeClause := ""
	if interval != "" {
		timeClause = fmt.Sprintf("WHERE created_at >= NOW() - INTERVAL '%s'", interval)
	}

	// Single pass over credit_transactions — bucket each row by type via
	// FILTER clauses so we only scan the period once.
	query := fmt.Sprintf(`
		SELECT
			COALESCE(SUM(amount) FILTER (WHERE type = 'TOPUP'), 0)         AS topup,
			COALESCE(SUM(amount) FILTER (WHERE type = 'PURCHASE'), 0)      AS purchase,
			COALESCE(SUM(-amount) FILTER (WHERE type = 'BOOST_SPEND'), 0)  AS boost,
			COALESCE(SUM(-amount) FILTER (WHERE type = 'AD_SPEND'), 0)     AS ad,
			COALESCE(SUM(-amount) FILTER (WHERE type = 'REFUND'), 0)       AS refund,
			COALESCE(SUM(amount) FILTER (WHERE type = 'PROMO'), 0)         AS promo,
			COUNT(*)                                                       AS tx_count
		FROM credit_transactions
		%s
	`, timeClause)

	summary := &models.AdminRevenueSummary{Period: period}
	err := r.db.Pool.QueryRow(ctx, query).Scan(
		&summary.TopupRevenue,
		&summary.PurchaseRevenue,
		&summary.BoostSpend,
		&summary.AdSpend,
		&summary.Refunds,
		&summary.PromoCost,
		&summary.TransactionCount,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to summarize revenue: %w", err)
	}

	summary.GrossRevenue = summary.TopupRevenue + summary.PurchaseRevenue
	summary.NetRevenue = summary.GrossRevenue - summary.Refunds

	// Outstanding credits across all wallets — gauges deferred liability.
	if err := r.db.Pool.QueryRow(ctx,
		"SELECT COALESCE(SUM(balance), 0) FROM credit_balances",
	).Scan(&summary.InCirculation); err != nil {
		// Soft fail — circulation is a nice-to-have, don't block the report.
		summary.InCirculation = 0
	}

	return summary, nil
}

func (r *adminRepository) GetTopContent(ctx context.Context, period, metric string, limit int) ([]*models.AdminTopContentItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	// Whitelist metric so the ORDER BY substitution stays SQL-safe — never
	// interpolate user input directly into an ORDER BY clause without a
	// fixed allowlist.
	var orderCol string
	switch metric {
	case "comments":
		orderCol = "total_comments"
	case "shares":
		orderCol = "total_shares"
	default:
		orderCol = "total_likes"
	}

	interval := periodToInterval(period)
	timeClause := ""
	if interval != "" {
		timeClause = fmt.Sprintf("AND p.created_at >= NOW() - INTERVAL '%s'", interval)
	}

	// posts.status is BOOLEAN — true = visible. CASE-convert to the
	// canonical "ACTIVE"/"HIDDEN" labels so the JSON response matches the
	// rest of the admin API. LEFT JOIN LATERAL pulls the first attachment
	// per post so the admin panel can render a thumbnail; LIMIT 1 keeps
	// the join cheap even on multi-attachment posts.
	query := fmt.Sprintf(`
		SELECT
			p.id, p.type,
			p.title, p.description,
			CASE WHEN p.status = true THEN 'ACTIVE' ELSE 'HIDDEN' END,
			p.user_id,
			COALESCE(u.email, ''), COALESCE(pr.first_name || ' ' || pr.last_name, ''),
			p.total_likes, p.total_comments, p.total_shares,
			0 AS report_count,
			p.created_at, p.updated_at,
			p.%s AS score,
			att.preview_url,
			att.preview_mime_type
		FROM posts p
		JOIN users u ON u.id = p.user_id
		LEFT JOIN profiles pr ON pr.id = p.user_id
		LEFT JOIN LATERAL (
			SELECT
				a.photo->>'url'       AS preview_url,
				a.photo->>'mime_type' AS preview_mime_type
			FROM attachments a
			WHERE a.post_id = p.id AND a.deleted_at IS NULL
			ORDER BY a.created_at ASC
			LIMIT 1
		) att ON TRUE
		WHERE p.deleted_at IS NULL
		  AND p.status = true
		  %s
		ORDER BY p.%s DESC, p.created_at DESC
		LIMIT $1
	`, orderCol, timeClause, orderCol)

	rows, err := r.db.Pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list top content: %w", err)
	}
	defer rows.Close()

	out := make([]*models.AdminTopContentItem, 0, limit)
	for rows.Next() {
		item := &models.AdminTopContentItem{}
		if err := rows.Scan(
			&item.ID, &item.Type,
			&item.Title, &item.Description,
			&item.Status, &item.AuthorID,
			&item.AuthorEmail, &item.AuthorName,
			&item.TotalLikes, &item.TotalComments, &item.TotalShares,
			&item.ReportCount,
			&item.CreatedAt, &item.UpdatedAt,
			&item.Score,
			&item.PreviewURL,
			&item.PreviewMimeType,
		); err != nil {
			return nil, fmt.Errorf("failed to scan top content row: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating top content: %w", err)
	}
	return out, nil
}

func (r *adminRepository) ListUsers(ctx context.Context, filter *models.AdminUserFilter) ([]*models.AdminUserResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	conditions = append(conditions, "u.deleted_at IS NULL")

	if filter.Search != "" {
		conditions = append(conditions, fmt.Sprintf(`(u.email ILIKE $%d ESCAPE '\' OR p.first_name ILIKE $%d ESCAPE '\' OR p.last_name ILIKE $%d ESCAPE '\')`, argIndex, argIndex, argIndex))
		args = append(args, "%"+EscapeLike(filter.Search)+"%")
		argIndex++
	}

	if filter.Role != "" {
		conditions = append(conditions, fmt.Sprintf("u.role = $%d", argIndex))
		args = append(args, filter.Role)
		argIndex++
	}

	switch filter.Status {
	case "suspended":
		conditions = append(conditions, "u.locked_until > NOW()")
	case "active":
		conditions = append(conditions, "(u.locked_until IS NULL OR u.locked_until <= NOW())")
	}

	if filter.Province != "" {
		conditions = append(conditions, fmt.Sprintf("p.province = $%d", argIndex))
		args = append(args, filter.Province)
		argIndex++
	}

	whereClause := strings.Join(conditions, " AND ")

	countQuery := fmt.Sprintf(`
		SELECT COUNT(*)
		FROM users u
		LEFT JOIN profiles p ON u.id = p.id
		WHERE %s
	`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	sortBy := "u.created_at"
	switch filter.SortBy {
	case "email":
		sortBy = "u.email"
	case "name":
		sortBy = "p.first_name"
	}

	sortDir := "DESC"
	if filter.SortDir == "asc" {
		sortDir = "ASC"
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT
			u.id, u.email, u.phone, u.email_verified, u.mfa_enabled, u.role,
			p.first_name, p.last_name, p.avatar, p.cover, p.country, p.province, p.district, p.neighborhood, p.is_complete,
			u.oauth_provider,
			u.locked_until, u.last_login_at, u.created_at,
			(SELECT COUNT(*) FROM posts WHERE user_id = u.id AND deleted_at IS NULL) as posts_count,
			(SELECT COUNT(*) FROM user_follows WHERE following_id = u.id) as followers_count,
			(SELECT COUNT(*) FROM user_follows WHERE follower_id = u.id) as following_count,
			COALESCE(cr.name, '') as custom_role_name,
			(SELECT CASE
				WHEN s.device_info::text ILIKE '%%iphone%%' OR s.device_info::text ILIKE '%%ipad%%'
				     OR s.device_info::text ILIKE '%%ipod%%' OR s.user_agent ILIKE '%%cfnetwork%%'
				     OR s.user_agent ILIKE '%%darwin%%' THEN 'iOS'
				WHEN s.device_info::text ILIKE '%%android%%' OR s.user_agent ILIKE '%%android%%' THEN 'Android'
				WHEN s.user_agent ILIKE '%%mozilla%%' THEN 'Web'
				ELSE NULL END
			 FROM user_sessions s WHERE s.user_id = u.id
			 ORDER BY s.created_at DESC LIMIT 1) as last_platform
		FROM users u
		LEFT JOIN profiles p ON u.id = p.id
		LEFT JOIN custom_roles cr ON cr.id = u.custom_role_id
		WHERE %s
		ORDER BY %s %s
		LIMIT $%d OFFSET $%d
	`, whereClause, sortBy, sortDir, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var users []*models.AdminUserResponse
	for rows.Next() {
		user := &models.AdminUserResponse{}
		err := rows.Scan(
			&user.ID, &user.Email, &user.Phone, &user.EmailVerified, &user.MFAEnabled, &user.Role,
			&user.FirstName, &user.LastName, &user.Avatar, &user.Cover,
			&user.Country, &user.Province, &user.District, &user.Neighborhood,
			&user.IsComplete,
			&user.OAuthProvider,
			&user.LockedUntil, &user.LastLoginAt, &user.CreatedAt,
			&user.PostsCount, &user.FollowersCount, &user.FollowingCount,
			&user.CustomRoleName, &user.LastPlatform,
		)
		if err != nil {
			return nil, 0, err
		}
		user.IsSuspended = user.LockedUntil != nil && user.LockedUntil.After(time.Now())
		users = append(users, user)
	}

	return users, totalCount, nil
}

func (r *adminRepository) GetUserByID(ctx context.Context, userID string) (*models.AdminUserResponse, error) {
	query := `
		SELECT
			u.id, u.email, u.phone, u.email_verified, u.mfa_enabled, u.role,
			p.first_name, p.last_name, p.avatar, p.cover, p.country, p.province, p.district, p.neighborhood, p.is_complete,
			u.oauth_provider,
			ST_X(p.location::geometry) as longitude,
			ST_Y(p.location::geometry) as latitude,
			u.locked_until, u.last_login_at, u.created_at,
			(SELECT COUNT(*) FROM posts WHERE user_id = u.id AND deleted_at IS NULL) as posts_count,
			(SELECT COUNT(*) FROM user_follows WHERE following_id = u.id) as followers_count,
			(SELECT COUNT(*) FROM user_follows WHERE follower_id = u.id) as following_count
		FROM users u
		LEFT JOIN profiles p ON u.id = p.id
		WHERE u.id = $1 AND u.deleted_at IS NULL
	`

	user := &models.AdminUserResponse{}
	var longitude, latitude *float64
	err := r.db.Pool.QueryRow(ctx, query, userID).Scan(
		&user.ID, &user.Email, &user.Phone, &user.EmailVerified, &user.MFAEnabled, &user.Role,
		&user.FirstName, &user.LastName, &user.Avatar, &user.Cover,
		&user.Country, &user.Province, &user.District, &user.Neighborhood,
		&user.IsComplete,
		&user.OAuthProvider,
		&longitude, &latitude,
		&user.LockedUntil, &user.LastLoginAt, &user.CreatedAt,
		&user.PostsCount, &user.FollowersCount, &user.FollowingCount,
	)
	if err != nil {
		return nil, err
	}
	user.Longitude = longitude
	user.Latitude = latitude
	user.IsSuspended = user.LockedUntil != nil && user.LockedUntil.After(time.Now())
	return user, nil
}

func (r *adminRepository) GetUserBio(ctx context.Context, userID string) (*string, error) {
	query := `SELECT bio FROM profiles WHERE id = $1`
	var bio *string
	err := r.db.Pool.QueryRow(ctx, query, userID).Scan(&bio)
	if err != nil {
		return nil, nil // bio not found is okay
	}
	return bio, nil
}

func (r *adminRepository) GetUserPosts(ctx context.Context, userID string, limit int) ([]*models.AdminPostResponse, error) {
	if limit <= 0 {
		limit = 10
	}

	query := `
		SELECT 
			p.id, p.type, p.title, p.description,
			CASE WHEN p.status = true THEN 'ACTIVE' ELSE 'HIDDEN' END as status,
			p.user_id::text as author_id,
			u.email as author_email,
			COALESCE(NULLIF(trim(COALESCE(pr.first_name,'') || ' ' || COALESCE(pr.last_name,'')), ''), u.email) as author_name,
			p.total_likes, p.total_comments, p.total_shares,
			(SELECT COUNT(*) FROM post_reports WHERE post_id = p.id) as report_count,
			p.created_at, p.updated_at
		FROM posts p
		JOIN users u ON p.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE p.deleted_at IS NULL AND p.user_id = $1
		ORDER BY p.created_at DESC
		LIMIT $2
	`

	rows, err := r.db.Pool.Query(ctx, query, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []*models.AdminPostResponse
	for rows.Next() {
		post := &models.AdminPostResponse{}
		err := rows.Scan(
			&post.ID, &post.Type, &post.Title, &post.Description, &post.Status,
			&post.AuthorID, &post.AuthorEmail, &post.AuthorName,
			&post.TotalLikes, &post.TotalComments, &post.TotalShares,
			&post.ReportCount,
			&post.CreatedAt, &post.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}

	if posts == nil {
		posts = []*models.AdminPostResponse{}
	}
	return posts, nil
}

func (r *adminRepository) GetUserBusinesses(ctx context.Context, userID string) ([]*models.AdminBusinessResponse, error) {
	query := `
		SELECT 
			bp.id, bp.name, bp.description,
			CASE WHEN bp.status = true THEN 'ACTIVE' ELSE 'INACTIVE' END as status,
			bp.user_id, u.email,
			COALESCE(NULLIF(trim(COALESCE(pr.first_name,'') || ' ' || COALESCE(pr.last_name,'')), ''), u.email) as owner_name,
			bp.avatar, bp.province,
			bp.total_follow, bp.total_views,
			(SELECT COUNT(*) FROM business_reports WHERE business_id = bp.id) as report_count,
			bp.created_at
		FROM business_profiles bp
		JOIN users u ON bp.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE bp.user_id = $1 AND bp.deleted_at IS NULL
		ORDER BY bp.created_at DESC
	`

	rows, err := r.db.Pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var businesses []*models.AdminBusinessResponse
	for rows.Next() {
		b := &models.AdminBusinessResponse{}
		err := rows.Scan(
			&b.ID, &b.Name, &b.Description, &b.Status,
			&b.OwnerID, &b.OwnerEmail, &b.OwnerName,
			&b.Avatar, &b.Province,
			&b.TotalFollow, &b.TotalViews,
			&b.ReportCount,
			&b.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		businesses = append(businesses, b)
	}

	if businesses == nil {
		businesses = []*models.AdminBusinessResponse{}
	}
	return businesses, nil
}

func (r *adminRepository) SuspendUser(ctx context.Context, userID string, until time.Time) error {
	query := `UPDATE users SET locked_until = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, until, userID)
	return err
}

func (r *adminRepository) UnsuspendUser(ctx context.Context, userID string) error {
	query := `UPDATE users SET locked_until = NULL, updated_at = NOW() WHERE id = $1`
	_, err := r.db.Pool.Exec(ctx, query, userID)
	return err
}

func (r *adminRepository) UpdateUserRole(ctx context.Context, userID string, role models.UserRole) error {
	query := `UPDATE users SET role = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, role, userID)
	return err
}

func (r *adminRepository) DeleteUser(ctx context.Context, userID string) error {
	query := `UPDATE users SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1`
	_, err := r.db.Pool.Exec(ctx, query, userID)
	return err
}

func (r *adminRepository) ListPosts(ctx context.Context, filter *models.AdminPostFilter) ([]*models.AdminPostResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	conditions = append(conditions, "p.deleted_at IS NULL")

	if filter.Search != "" {
		conditions = append(conditions, fmt.Sprintf(`(p.title ILIKE $%d ESCAPE '\' OR p.description ILIKE $%d ESCAPE '\')`, argIndex, argIndex))
		args = append(args, "%"+EscapeLike(filter.Search)+"%")
		argIndex++
	}

	if filter.Type != "" && filter.Type != "all" {
		conditions = append(conditions, fmt.Sprintf("p.type = $%d", argIndex))
		args = append(args, filter.Type)
		argIndex++
	}

	if filter.Status != "" {
		// posts.status is boolean: true = visible, false = hidden
		statusBool := filter.Status == "ACTIVE" || filter.Status == "true"
		conditions = append(conditions, fmt.Sprintf("p.status = $%d", argIndex))
		args = append(args, statusBool)
		argIndex++
	}

	if filter.UserID != "" {
		conditions = append(conditions, fmt.Sprintf("p.user_id = $%d", argIndex))
		args = append(args, filter.UserID)
		argIndex++
	}

	if filter.Reported {
		conditions = append(conditions, "EXISTS (SELECT 1 FROM post_reports pr WHERE pr.post_id = p.id)")
	}

	whereClause := strings.Join(conditions, " AND ")

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM posts p WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	sortBy := "p.created_at"
	sortDir := "DESC"
	if filter.SortDir == "asc" {
		sortDir = "ASC"
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT 
			p.id, p.type, p.title, p.description,
			CASE WHEN p.status = true THEN 'ACTIVE' ELSE 'HIDDEN' END as status,
			COALESCE(p.user_id::text, p.business_id::text, '') as author_id,
			COALESCE(u.email, '') as author_email,
			COALESCE(NULLIF(trim(pr.first_name || ' ' || pr.last_name), ''), u.email, bp.name, '—') as author_name,
			p.total_likes, p.total_comments, p.total_shares,
			(SELECT COUNT(*) FROM post_reports WHERE post_id = p.id) as report_count,
			p.created_at, p.updated_at
		FROM posts p
		LEFT JOIN users u ON p.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		LEFT JOIN business_profiles bp ON p.business_id = bp.id
		WHERE %s
		ORDER BY %s %s
		LIMIT $%d OFFSET $%d
	`, whereClause, sortBy, sortDir, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var posts []*models.AdminPostResponse
	for rows.Next() {
		post := &models.AdminPostResponse{}
		err := rows.Scan(
			&post.ID, &post.Type, &post.Title, &post.Description, &post.Status,
			&post.AuthorID, &post.AuthorEmail, &post.AuthorName,
			&post.TotalLikes, &post.TotalComments, &post.TotalShares,
			&post.ReportCount,
			&post.CreatedAt, &post.UpdatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		posts = append(posts, post)
	}

	return posts, totalCount, nil
}

func (r *adminRepository) GetPostByID(ctx context.Context, postID string) (*models.AdminPostDetailResponse, error) {
	query := `
		SELECT 
			p.id, p.type, p.title, p.description,
			CASE WHEN p.status = true THEN 'ACTIVE' ELSE 'HIDDEN' END as status,
			COALESCE(p.visibility::text, 'PUBLIC') as visibility,
			COALESCE(p.user_id::text, p.business_id::text, '') as author_id,
			COALESCE(u.email, '') as author_email,
			COALESCE(NULLIF(trim(COALESCE(pr.first_name,'') || ' ' || COALESCE(pr.last_name,'')), ''), u.email, bp.name, '—') as author_name,
			pr.avatar,
			p.business_id, bp.name as business_name,
			p.category_id,
			(SELECT sc.name FROM sell_categories sc WHERE sc.id = p.category_id) as category_name,
			p.currency, p.price, p.discount, p.free, p.sold, p.is_promoted, p.contact_no,
			p.start_date, p.end_date, p.event_state::text,
			p.interested_count, p.going_count,
			p.country, p.province, p.district, p.neighborhood,
			ST_X(p.address_location::geometry) as longitude,
			ST_Y(p.address_location::geometry) as latitude,
			p.total_likes, p.total_comments, p.total_shares,
			(SELECT COUNT(*) FROM post_reports WHERE post_id = p.id) as report_count,
			p.created_at, p.updated_at
		FROM posts p
		LEFT JOIN users u ON p.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		LEFT JOIN business_profiles bp ON p.business_id = bp.id
		WHERE p.id = $1 AND p.deleted_at IS NULL
	`

	post := &models.AdminPostDetailResponse{}
	var authorAvatar *models.Photo
	var eventState *string
	var longitude, latitude *float64
	err := r.db.Pool.QueryRow(ctx, query, postID).Scan(
		&post.ID, &post.Type, &post.Title, &post.Description, &post.Status,
		&post.Visibility,
		&post.AuthorID, &post.AuthorEmail, &post.AuthorName,
		&authorAvatar,
		&post.BusinessID, &post.BusinessName,
		&post.CategoryID, &post.CategoryName,
		&post.Currency, &post.Price, &post.Discount, &post.Free, &post.Sold, &post.IsPromoted, &post.ContactNo,
		&post.StartDate, &post.EndDate, &eventState,
		&post.InterestedCount, &post.GoingCount,
		&post.Country, &post.Province, &post.District, &post.Neighborhood,
		&longitude, &latitude,
		&post.TotalLikes, &post.TotalComments, &post.TotalShares,
		&post.ReportCount,
		&post.CreatedAt, &post.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	post.AuthorAvatar = authorAvatar
	post.EventState = eventState
	post.Longitude = longitude
	post.Latitude = latitude

	// Fetch attachments
	attachRows, err := r.db.Pool.Query(ctx, `
		SELECT id, photo FROM attachments
		WHERE post_id = $1 AND deleted_at IS NULL
		ORDER BY created_at
	`, postID)
	if err != nil {
		return nil, err
	}
	defer attachRows.Close()

	post.Attachments = []models.AttachmentResponse{}
	for attachRows.Next() {
		var a models.AttachmentResponse
		if err := attachRows.Scan(&a.ID, &a.Photo); err != nil {
			return nil, err
		}
		post.Attachments = append(post.Attachments, a)
	}

	return post, nil
}

func (r *adminRepository) GetPostComments(ctx context.Context, postID string) ([]models.AdminPostCommentResponse, error) {
	query := `
		SELECT
			c.id, c.text,
			c.user_id, u.email,
			COALESCE(NULLIF(trim(COALESCE(pr.first_name,'') || ' ' || COALESCE(pr.last_name,'')), ''), u.email) as author_name,
			pr.avatar,
			c.parent_comment_id,
			c.total_likes, c.total_replies,
			(SELECT COUNT(*) FROM comment_reports WHERE comment_id = c.id) as report_count,
			c.created_at
		FROM post_comments c
		JOIN users u ON c.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE c.post_id = $1 AND c.deleted_at IS NULL
		ORDER BY c.created_at ASC
	`

	rows, err := r.db.Pool.Query(ctx, query, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type commentRow struct {
		models.AdminPostCommentResponse
		ParentID *string
	}
	var allComments []commentRow

	for rows.Next() {
		var cr commentRow
		var avatar *models.Photo
		var parentID *string
		err := rows.Scan(
			&cr.ID, &cr.Text,
			&cr.AuthorID, &cr.AuthorEmail, &cr.AuthorName,
			&avatar,
			&parentID,
			&cr.TotalLikes, &cr.TotalReplies,
			&cr.ReportCount,
			&cr.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		cr.AuthorAvatar = avatar
		cr.ParentID = parentID
		cr.Replies = []models.AdminPostCommentResponse{}
		allComments = append(allComments, cr)
	}

	// Build tree: top-level comments + nested replies
	commentMap := make(map[string]*models.AdminPostCommentResponse)
	var topLevel []models.AdminPostCommentResponse

	for i := range allComments {
		c := allComments[i].AdminPostCommentResponse
		commentMap[c.ID] = &c
	}

	for i := range allComments {
		c := allComments[i]
		if c.ParentID != nil {
			if parent, ok := commentMap[*c.ParentID]; ok {
				parent.Replies = append(parent.Replies, c.AdminPostCommentResponse)
			}
		}
	}

	for i := range allComments {
		if allComments[i].ParentID == nil {
			if built, ok := commentMap[allComments[i].ID]; ok {
				topLevel = append(topLevel, *built)
			}
		}
	}

	if topLevel == nil {
		topLevel = []models.AdminPostCommentResponse{}
	}
	return topLevel, nil
}

func (r *adminRepository) UpdatePostStatus(ctx context.Context, postID, status string) error {
	// posts.status is boolean: ACTIVE = true, HIDDEN = false
	statusBool := status == "ACTIVE" || status == "true"
	query := `UPDATE posts SET status = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, statusBool, postID)
	return err
}

// UpdatePost applies a partial admin override. Each pointer column is
// included only when non-nil so a no-op field stays untouched. The status
// string maps to the boolean column (ACTIVE→true, HIDDEN→false).
func (r *adminRepository) UpdatePost(ctx context.Context, postID string, req *models.AdminUpdatePostRequest) error {
	set := []string{}
	args := []any{postID}
	add := func(col string, val any) {
		args = append(args, val)
		set = append(set, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if req.Title != nil {
		add("title", *req.Title)
	}
	if req.Description != nil {
		add("description", *req.Description)
	}
	if req.Status != nil {
		add("status", *req.Status == "ACTIVE")
	}
	if req.Visibility != nil {
		add("visibility", *req.Visibility)
	}
	if req.IsPromoted != nil {
		add("is_promoted", *req.IsPromoted)
	}
	if req.Free != nil {
		add("free", *req.Free)
	}
	if req.Sold != nil {
		add("sold", *req.Sold)
	}
	if req.ContactNo != nil {
		add("contact_no", *req.ContactNo)
	}
	if req.Currency != nil {
		add("currency", *req.Currency)
	}
	if req.Price != nil {
		add("price", *req.Price)
	}
	if req.Discount != nil {
		add("discount", *req.Discount)
	}
	if len(set) == 0 {
		return nil
	}
	set = append(set, "updated_at = NOW()")
	q := fmt.Sprintf(`UPDATE posts SET %s WHERE id = $1`, strings.Join(set, ", "))
	_, err := r.db.Pool.Exec(ctx, q, args...)
	return err
}

func (r *adminRepository) DeletePost(ctx context.Context, postID string) error {
	query := `UPDATE posts SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1`
	_, err := r.db.Pool.Exec(ctx, query, postID)
	return err
}

func (r *adminRepository) GetCommentByID(ctx context.Context, commentID string) (*models.AdminCommentDetailResponse, error) {
	query := `
		SELECT 
			c.id, c.text, c.post_id, p.title,
			c.user_id, u.email, COALESCE(NULLIF(trim(pr.first_name || ' ' || pr.last_name), ''), u.email) as author_name,
			c.total_likes,
			(SELECT COUNT(*) FROM comment_reports WHERE comment_id = c.id) as report_count,
			c.created_at, c.deleted_at
		FROM post_comments c
		LEFT JOIN posts p ON c.post_id = p.id
		LEFT JOIN users u ON c.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE c.id = $1
	`
	out := &models.AdminCommentDetailResponse{}
	var postTitle *string
	err := r.db.Pool.QueryRow(ctx, query, commentID).Scan(
		&out.ID, &out.Content, &out.PostID, &postTitle,
		&out.AuthorID, &out.AuthorEmail, &out.AuthorName,
		&out.TotalLikes, &out.ReportCount,
		&out.CreatedAt, &out.DeletedAt,
	)
	if err != nil {
		return nil, err
	}
	out.PostTitle = postTitle
	return out, nil
}

func (r *adminRepository) ListComments(ctx context.Context, filter *models.AdminCommentFilter) ([]*models.AdminCommentResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	conditions = append(conditions, "c.deleted_at IS NULL")

	if filter.CommentID != "" {
		conditions = append(conditions, fmt.Sprintf("c.id = $%d", argIndex))
		args = append(args, filter.CommentID)
		argIndex++
	}

	if filter.Search != "" {
		conditions = append(conditions, fmt.Sprintf(`c.text ILIKE $%d ESCAPE '\'`, argIndex))
		args = append(args, "%"+EscapeLike(filter.Search)+"%")
		argIndex++
	}

	if filter.PostID != "" {
		conditions = append(conditions, fmt.Sprintf("c.post_id = $%d", argIndex))
		args = append(args, filter.PostID)
		argIndex++
	}

	if filter.UserID != "" {
		conditions = append(conditions, fmt.Sprintf("c.user_id = $%d", argIndex))
		args = append(args, filter.UserID)
		argIndex++
	}

	if filter.Reported {
		conditions = append(conditions, "EXISTS (SELECT 1 FROM comment_reports cr WHERE cr.comment_id = c.id)")
	}

	whereClause := strings.Join(conditions, " AND ")

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM post_comments c WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT 
			c.id, c.text, c.post_id, p.title,
			c.user_id, u.email, COALESCE(NULLIF(trim(pr.first_name || ' ' || pr.last_name), ''), u.email) as author_name,
			c.total_likes,
			(SELECT COUNT(*) FROM comment_reports WHERE comment_id = c.id) as report_count,
			c.created_at
		FROM post_comments c
		JOIN posts p ON c.post_id = p.id
		JOIN users u ON c.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE %s
		ORDER BY c.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var comments []*models.AdminCommentResponse
	for rows.Next() {
		comment := &models.AdminCommentResponse{}
		err := rows.Scan(
			&comment.ID, &comment.Content, &comment.PostID, &comment.PostTitle,
			&comment.AuthorID, &comment.AuthorEmail, &comment.AuthorName,
			&comment.TotalLikes, &comment.ReportCount,
			&comment.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		comments = append(comments, comment)
	}

	return comments, totalCount, nil
}

func (r *adminRepository) DeleteComment(ctx context.Context, commentID string) error {
	query := `UPDATE post_comments SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1`
	_, err := r.db.Pool.Exec(ctx, query, commentID)
	return err
}

func (r *adminRepository) UpdateCommentContent(ctx context.Context, commentID, content string) error {
	result, err := r.db.Pool.Exec(ctx,
		`UPDATE post_comments SET text = $2, updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`,
		commentID, content)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return fmt.Errorf("comment not found")
	}
	return nil
}

// RestoreComment clears deleted_at for a soft-deleted comment (unhide)
func (r *adminRepository) RestoreComment(ctx context.Context, commentID string) error {
	query := `UPDATE post_comments SET deleted_at = NULL, updated_at = NOW() WHERE id = $1`
	result, err := r.db.Pool.Exec(ctx, query, commentID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return fmt.Errorf("comment not found or not deleted")
	}
	return nil
}

// ResolveCommentReportsByCommentID sets report_status = 'RESOLVED' for all reports targeting this comment
func (r *adminRepository) ResolveCommentReportsByCommentID(ctx context.Context, commentID string) error {
	query := `UPDATE comment_reports SET report_status = 'RESOLVED', updated_at = NOW() WHERE comment_id = $1`
	_, err := r.db.Pool.Exec(ctx, query, commentID)
	return err
}

func (r *adminRepository) ListBusinesses(ctx context.Context, filter *models.AdminBusinessFilter) ([]*models.AdminBusinessResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	// Soft-delete handling: status=DELETED → only deleted rows; include_deleted
	// flag → both live and deleted; otherwise live only.
	switch {
	case filter.Status == "DELETED":
		conditions = append(conditions, "b.deleted_at IS NOT NULL")
	case filter.IncludeDeleted:
		// no deleted_at filter — show both
	default:
		conditions = append(conditions, "b.deleted_at IS NULL")
	}

	if filter.Search != "" {
		conditions = append(conditions, fmt.Sprintf(`(b.name ILIKE $%d ESCAPE '\' OR b.description ILIKE $%d ESCAPE '\')`, argIndex, argIndex))
		args = append(args, "%"+EscapeLike(filter.Search)+"%")
		argIndex++
	}

	if filter.Status != "" && filter.Status != "DELETED" {
		// Convert string status to boolean (status column is boolean in DB)
		// ACTIVE = true, anything else (PENDING, SUSPENDED, REJECTED) = false
		statusBool := filter.Status == "ACTIVE"
		conditions = append(conditions, fmt.Sprintf("b.status = $%d", argIndex))
		args = append(args, statusBool)
		argIndex++
	}

	if filter.Province != "" {
		conditions = append(conditions, fmt.Sprintf(`b.province ILIKE $%d ESCAPE '\'`, argIndex))
		args = append(args, "%"+EscapeLike(filter.Province)+"%")
		argIndex++
	}

	if filter.Category != "" {
		conditions = append(conditions, fmt.Sprintf(`
			EXISTS (
				SELECT 1 FROM business_categories bc
				JOIN categories c ON bc.category_id = c.id
				WHERE bc.business_id = b.id AND c.name ILIKE $%d ESCAPE '\'
			)
		`, argIndex))
		args = append(args, "%"+EscapeLike(filter.Category)+"%")
		argIndex++
	}

	// Guard against empty conditions: include_deleted with no other filters
	// removes every WHERE-clause member, which would produce `WHERE ` —
	// invalid SQL. Pin a tautology so the clause stays well-formed.
	if len(conditions) == 0 {
		conditions = append(conditions, "1=1")
	}
	whereClause := strings.Join(conditions, " AND ")

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM business_profiles b WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT
			b.id, b.name, b.description,
			CASE
				WHEN b.deleted_at IS NOT NULL THEN 'DELETED'
				WHEN b.status = true THEN 'ACTIVE'
				ELSE 'INACTIVE'
			END as status,
			b.user_id, u.email, COALESCE(pr.first_name || ' ' || pr.last_name, u.email) as owner_name,
			b.avatar, b.province, b.total_follow, b.total_views,
			(SELECT COUNT(*) FROM business_reports WHERE business_id = b.id) as report_count,
			b.created_at
		FROM business_profiles b
		JOIN users u ON b.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE %s
		ORDER BY b.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var businesses []*models.AdminBusinessResponse
	for rows.Next() {
		business := &models.AdminBusinessResponse{}
		err := rows.Scan(
			&business.ID, &business.Name, &business.Description, &business.Status,
			&business.OwnerID, &business.OwnerEmail, &business.OwnerName,
			&business.Avatar, &business.Province, &business.TotalFollow, &business.TotalViews,
			&business.ReportCount,
			&business.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		businesses = append(businesses, business)
	}

	return businesses, totalCount, nil
}

func (r *adminRepository) GetBusinessByID(ctx context.Context, businessID string) (*models.AdminBusinessDetailResponse, error) {
	query := `
		SELECT 
			b.id, b.name, b.license_no, b.description, b.address,
			b.phone_number, b.email, b.website,
			b.avatar, b.avatar_color, b.cover,
			CASE
				WHEN b.deleted_at IS NOT NULL THEN 'DELETED'
				WHEN b.status = true THEN 'ACTIVE'
				ELSE 'INACTIVE'
			END as status,
			b.additional_info,
			b.country, b.province, b.district, b.neighborhood,
			ST_X(b.address_location::geometry) as longitude,
			ST_Y(b.address_location::geometry) as latitude,
			b.show_location,
			b.user_id, u.email,
			COALESCE(NULLIF(trim(COALESCE(pr.first_name,'') || ' ' || COALESCE(pr.last_name,'')), ''), u.email) as owner_name,
			pr.avatar as owner_avatar,
			b.total_follow, b.total_views,
			(SELECT COUNT(*) FROM posts WHERE business_id = b.id AND deleted_at IS NULL) as total_posts,
			(SELECT COUNT(*) FROM business_reports WHERE business_id = b.id) as report_count,
			b.created_at, b.updated_at
		FROM business_profiles b
		JOIN users u ON b.user_id = u.id
		LEFT JOIN profiles pr ON u.id = pr.id
		WHERE b.id = $1
	`

	business := &models.AdminBusinessDetailResponse{}
	var longitude, latitude *float64
	err := r.db.Pool.QueryRow(ctx, query, businessID).Scan(
		&business.ID, &business.Name, &business.LicenseNo, &business.Description, &business.Address,
		&business.PhoneNumber, &business.Email, &business.Website,
		&business.Avatar, &business.AvatarColor, &business.Cover,
		&business.Status,
		&business.AdditionalInfo,
		&business.Country, &business.Province, &business.District, &business.Neighborhood,
		&longitude, &latitude,
		&business.ShowLocation,
		&business.OwnerID, &business.OwnerEmail, &business.OwnerName,
		&business.OwnerAvatar,
		&business.TotalFollow, &business.TotalViews, &business.TotalPosts,
		&business.ReportCount,
		&business.CreatedAt, &business.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	business.Longitude = longitude
	business.Latitude = latitude
	return business, nil
}

func (r *adminRepository) GetBusinessPosts(ctx context.Context, businessID string, limit int) ([]*models.AdminPostResponse, error) {
	if limit <= 0 {
		limit = 10
	}

	query := `
		SELECT 
			p.id, p.type, p.title, p.description,
			CASE WHEN p.status = true THEN 'ACTIVE' ELSE 'HIDDEN' END as status,
			COALESCE(p.business_id::text, '') as author_id,
			'' as author_email,
			COALESCE(bp.name, '—') as author_name,
			p.total_likes, p.total_comments, p.total_shares,
			(SELECT COUNT(*) FROM post_reports WHERE post_id = p.id) as report_count,
			p.created_at, p.updated_at
		FROM posts p
		LEFT JOIN business_profiles bp ON p.business_id = bp.id
		WHERE p.business_id = $1 AND p.deleted_at IS NULL
		ORDER BY p.created_at DESC
		LIMIT $2
	`

	rows, err := r.db.Pool.Query(ctx, query, businessID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []*models.AdminPostResponse
	for rows.Next() {
		post := &models.AdminPostResponse{}
		err := rows.Scan(
			&post.ID, &post.Type, &post.Title, &post.Description, &post.Status,
			&post.AuthorID, &post.AuthorEmail, &post.AuthorName,
			&post.TotalLikes, &post.TotalComments, &post.TotalShares,
			&post.ReportCount,
			&post.CreatedAt, &post.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}

	if posts == nil {
		posts = []*models.AdminPostResponse{}
	}
	return posts, nil
}

func (r *adminRepository) GetBusinessHours(ctx context.Context, businessID string) ([]models.AdminBusinessHour, error) {
	query := `
		SELECT day, open_time::text, close_time::text, is_closed
		FROM business_hours
		WHERE business_profile_id = $1
		ORDER BY 
			CASE day 
				WHEN 'MONDAY' THEN 1
				WHEN 'TUESDAY' THEN 2
				WHEN 'WEDNESDAY' THEN 3
				WHEN 'THURSDAY' THEN 4
				WHEN 'FRIDAY' THEN 5
				WHEN 'SATURDAY' THEN 6
				WHEN 'SUNDAY' THEN 7
			END
	`

	rows, err := r.db.Pool.Query(ctx, query, businessID)
	if err != nil {
		return []models.AdminBusinessHour{}, nil
	}
	defer rows.Close()

	var hours []models.AdminBusinessHour
	for rows.Next() {
		var h models.AdminBusinessHour
		if err := rows.Scan(&h.Day, &h.OpenTime, &h.CloseTime, &h.IsClosed); err != nil {
			continue
		}
		hours = append(hours, h)
	}

	if hours == nil {
		hours = []models.AdminBusinessHour{}
	}
	return hours, nil
}

func (r *adminRepository) GetBusinessCategories(ctx context.Context, businessID string) ([]string, error) {
	query := `
		SELECT bc.name
		FROM business_profile_categories bpc
		JOIN business_categories bc ON bpc.business_category_id = bc.id
		WHERE bpc.business_profile_id = $1
		ORDER BY bc.name
	`

	rows, err := r.db.Pool.Query(ctx, query, businessID)
	if err != nil {
		return []string{}, nil
	}
	defer rows.Close()

	var categories []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			continue
		}
		categories = append(categories, name)
	}

	if categories == nil {
		categories = []string{}
	}
	return categories, nil
}

func (r *adminRepository) GetBusinessGallery(ctx context.Context, businessID string) ([]models.AttachmentResponse, error) {
	query := `
		SELECT id, photo
		FROM business_attachments
		WHERE business_profile_id = $1 AND deleted_at IS NULL
		ORDER BY created_at
	`

	rows, err := r.db.Pool.Query(ctx, query, businessID)
	if err != nil {
		return []models.AttachmentResponse{}, nil
	}
	defer rows.Close()

	var gallery []models.AttachmentResponse
	for rows.Next() {
		var a models.AttachmentResponse
		if err := rows.Scan(&a.ID, &a.Photo); err != nil {
			continue
		}
		gallery = append(gallery, a)
	}

	if gallery == nil {
		gallery = []models.AttachmentResponse{}
	}
	return gallery, nil
}

func (r *adminRepository) UpdateBusinessStatus(ctx context.Context, businessID, status string) error {
	// Convert string status to boolean (status column is boolean in DB)
	// ACTIVE = true, anything else (PENDING, SUSPENDED, REJECTED) = false
	statusBool := status == "ACTIVE"
	query := `UPDATE business_profiles SET status = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, statusBool, businessID)
	return err
}

func (r *adminRepository) DeleteBusiness(ctx context.Context, businessID string) error {
	query := `UPDATE business_profiles SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1`
	_, err := r.db.Pool.Exec(ctx, query, businessID)
	return err
}

// applyReportTriageFilters appends date-range + reason-substring SQL
// fragments to the report-list WHERE clause. Used by all four
// List<Type>Reports paths to keep date/text filters consistent.
func applyReportTriageFilters(
	filter *models.AdminReportFilter,
	conditions []string,
	args []interface{},
	argIndex int,
) ([]string, []interface{}, int) {
	if filter.From != "" {
		conditions = append(conditions, fmt.Sprintf("r.created_at >= $%d", argIndex))
		args = append(args, filter.From)
		argIndex++
	}
	if filter.To != "" {
		// Inclusive end-of-day so YYYY-MM-DD as `to` matches reports filed
		// at any time on that day.
		conditions = append(conditions, fmt.Sprintf("r.created_at < ($%d::date + INTERVAL '1 day')", argIndex))
		args = append(args, filter.To)
		argIndex++
	}
	if filter.Reason != "" {
		conditions = append(conditions, fmt.Sprintf(`r.reason ILIKE $%d ESCAPE '\'`, argIndex))
		args = append(args, "%"+EscapeLike(filter.Reason)+"%")
		argIndex++
	}
	return conditions, args, argIndex
}

func (r *adminRepository) ListPostReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminPostReportResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	if filter.PostID != "" {
		conditions = append(conditions, fmt.Sprintf("r.post_id = $%d", argIndex))
		args = append(args, filter.PostID)
		argIndex++
	}

	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("r.report_status = $%d", argIndex))
		args = append(args, filter.Status)
		argIndex++
	}

	conditions, args, argIndex = applyReportTriageFilters(filter, conditions, args, argIndex)

	whereClause := "1=1"
	if len(conditions) > 0 {
		whereClause = strings.Join(conditions, " AND ")
	}

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM post_reports r WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT 
			r.id, r.post_id, p.title,
			p.user_id, pu.email,
			r.user_id, ru.email,
			r.reason, r.additional_comments, r.report_status, r.created_at
		FROM post_reports r
		JOIN posts p ON r.post_id = p.id
		JOIN users pu ON p.user_id = pu.id
		JOIN users ru ON r.user_id = ru.id
		WHERE %s
		ORDER BY r.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	reports := []*models.AdminPostReportResponse{}
	for rows.Next() {
		report := &models.AdminPostReportResponse{}
		err := rows.Scan(
			&report.ID, &report.PostID, &report.PostTitle,
			&report.PostAuthorID, &report.PostAuthorEmail,
			&report.ReporterID, &report.ReporterEmail,
			&report.Reason, &report.AdditionalComments, &report.Status, &report.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		reports = append(reports, report)
	}

	return reports, totalCount, nil
}

func (r *adminRepository) GetPostReportByID(ctx context.Context, reportID string) (*models.AdminPostReportResponse, error) {
	// Use LEFT JOINs so we return the report even if the post or a user was deleted
	query := `
		SELECT 
			r.id, r.post_id,
			p.title,
			CASE 
				WHEN p.deleted_at IS NOT NULL THEN 'DELETED'
				WHEN p.status = false THEN 'HIDDEN'
				ELSE 'ACTIVE'
			END,
			COALESCE(p.user_id::text, ''),
			COALESCE(pu.email, ''),
			r.user_id::text,
			COALESCE(ru.email, ''),
			r.reason, r.additional_comments, r.report_status, r.created_at
		FROM post_reports r
		LEFT JOIN posts p ON r.post_id = p.id
		LEFT JOIN users pu ON p.user_id = pu.id
		LEFT JOIN users ru ON r.user_id = ru.id
		WHERE r.id = $1
	`
	report := &models.AdminPostReportResponse{}
	var postTitle *string
	err := r.db.Pool.QueryRow(ctx, query, reportID).Scan(
		&report.ID, &report.PostID,
		&postTitle, &report.PostStatus,
		&report.PostAuthorID, &report.PostAuthorEmail,
		&report.ReporterID, &report.ReporterEmail,
		&report.Reason, &report.AdditionalComments, &report.Status, &report.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	report.PostTitle = postTitle
	return report, nil
}

func (r *adminRepository) ListCommentReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminCommentReportResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	if filter.CommentID != "" {
		conditions = append(conditions, fmt.Sprintf("r.comment_id = $%d", argIndex))
		args = append(args, filter.CommentID)
		argIndex++
	}

	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("r.report_status = $%d", argIndex))
		args = append(args, filter.Status)
		argIndex++
	}

	conditions, args, argIndex = applyReportTriageFilters(filter, conditions, args, argIndex)

	whereClause := "1=1"
	if len(conditions) > 0 {
		whereClause = strings.Join(conditions, " AND ")
	}

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM comment_reports r WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT 
			r.id, r.comment_id,
			COALESCE(c.post_id::text, ''),
			COALESCE(c.text, ''),
			COALESCE(c.user_id::text, ''),
			COALESCE(cu.email, ''),
			r.user_id::text,
			COALESCE(ru.email, ''),
			r.reason, r.additional_comments, r.report_status, r.created_at
		FROM comment_reports r
		LEFT JOIN post_comments c ON r.comment_id = c.id
		LEFT JOIN users cu ON c.user_id = cu.id
		LEFT JOIN users ru ON r.user_id = ru.id
		WHERE %s
		ORDER BY r.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	reports := []*models.AdminCommentReportResponse{}
	for rows.Next() {
		report := &models.AdminCommentReportResponse{}
		err := rows.Scan(
			&report.ID, &report.CommentID, &report.PostID, &report.CommentContent,
			&report.CommentAuthorID, &report.CommentAuthorEmail,
			&report.ReporterID, &report.ReporterEmail,
			&report.Reason, &report.AdditionalComments, &report.Status, &report.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		reports = append(reports, report)
	}

	return reports, totalCount, nil
}

func (r *adminRepository) GetCommentReportByID(ctx context.Context, reportID string) (*models.AdminCommentReportResponse, error) {
	query := `
		SELECT 
			r.id, r.comment_id,
			COALESCE(c.post_id::text, ''),
			COALESCE(c.text, ''),
			COALESCE(c.user_id::text, ''),
			COALESCE(cu.email, ''),
			COALESCE((c.deleted_at IS NOT NULL), false),
			r.user_id::text,
			COALESCE(ru.email, ''),
			r.reason, r.additional_comments, r.report_status, r.created_at
		FROM comment_reports r
		LEFT JOIN post_comments c ON r.comment_id = c.id
		LEFT JOIN users cu ON c.user_id = cu.id
		LEFT JOIN users ru ON r.user_id = ru.id
		WHERE r.id = $1
	`
	report := &models.AdminCommentReportResponse{}
	err := r.db.Pool.QueryRow(ctx, query, reportID).Scan(
		&report.ID, &report.CommentID, &report.PostID, &report.CommentContent,
		&report.CommentAuthorID, &report.CommentAuthorEmail, &report.CommentHidden,
		&report.ReporterID, &report.ReporterEmail,
		&report.Reason, &report.AdditionalComments, &report.Status, &report.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return report, nil
}

func (r *adminRepository) ListUserReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminUserReportResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1
	if filter.ChatMessagesOnly {
		conditions = append(conditions, "r.message_id IS NOT NULL")
	}

	if filter.UserID != "" {
		conditions = append(conditions, fmt.Sprintf("r.reported_user = $%d", argIndex))
		args = append(args, filter.UserID)
		argIndex++
	}

	switch filter.Status {
	case "RESOLVED":
		conditions = append(conditions, "r.resolved = true")
	case "PENDING":
		conditions = append(conditions, "r.resolved = false")
	}

	conditions, args, argIndex = applyReportTriageFilters(filter, conditions, args, argIndex)

	whereClause := "1=1"
	if len(conditions) > 0 {
		whereClause = strings.Join(conditions, " AND ")
	}

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM user_reports r WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT 
			r.id, r.reported_user::text,
			COALESCE(ru.email, ''),
			COALESCE(rp.first_name || ' ' || rp.last_name, COALESCE(ru.email, '')),
			r.reported_by_id::text,
			COALESCE(rb.email, ''),
			r.reason, r.description, r.message_id::text, r.resolved, r.created_at
		FROM user_reports r
		LEFT JOIN users ru ON r.reported_user = ru.id
		LEFT JOIN profiles rp ON ru.id = rp.id
		LEFT JOIN users rb ON r.reported_by_id = rb.id
		WHERE %s
		ORDER BY r.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	reports := []*models.AdminUserReportResponse{}
	for rows.Next() {
		report := &models.AdminUserReportResponse{}
		err := rows.Scan(
			&report.ID, &report.ReportedUserID, &report.ReportedUserEmail, &report.ReportedUserName,
			&report.ReporterID, &report.ReporterEmail,
			&report.Reason, &report.Description, &report.MessageID, &report.Resolved, &report.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		reports = append(reports, report)
	}

	return reports, totalCount, nil
}

func (r *adminRepository) GetUserReportByID(ctx context.Context, reportID string) (*models.AdminUserReportResponse, error) {
	query := `
		SELECT 
			r.id, r.reported_user::text,
			COALESCE(ru.email, ''),
			COALESCE(rp.first_name || ' ' || rp.last_name, COALESCE(ru.email, '')),
			COALESCE((ru.locked_until IS NOT NULL AND ru.locked_until > NOW()), false),
			r.reported_by_id::text,
			COALESCE(rb.email, ''),
			r.reason, r.description, r.resolved, r.created_at
		FROM user_reports r
		LEFT JOIN users ru ON r.reported_user = ru.id
		LEFT JOIN profiles rp ON ru.id = rp.id
		LEFT JOIN users rb ON r.reported_by_id = rb.id
		WHERE r.id = $1
	`
	report := &models.AdminUserReportResponse{}
	err := r.db.Pool.QueryRow(ctx, query, reportID).Scan(
		&report.ID, &report.ReportedUserID, &report.ReportedUserEmail, &report.ReportedUserName,
		&report.ReportedUserSuspended,
		&report.ReporterID, &report.ReporterEmail,
		&report.Reason, &report.Description, &report.Resolved, &report.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return report, nil
}

func (r *adminRepository) ListBusinessReports(ctx context.Context, filter *models.AdminReportFilter) ([]*models.AdminBusinessReportResponse, int64, error) {
	var conditions []string
	var args []interface{}
	argIndex := 1

	if filter.BusinessID != "" {
		conditions = append(conditions, fmt.Sprintf("r.business_id = $%d", argIndex))
		args = append(args, filter.BusinessID)
		argIndex++
	}

	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("r.report_status = $%d", argIndex))
		args = append(args, filter.Status)
		argIndex++
	}

	conditions, args, argIndex = applyReportTriageFilters(filter, conditions, args, argIndex)

	whereClause := "1=1"
	if len(conditions) > 0 {
		whereClause = strings.Join(conditions, " AND ")
	}

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM business_reports r WHERE %s`, whereClause)

	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}

	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	query := fmt.Sprintf(`
		SELECT 
			r.id, r.business_id::text,
			COALESCE(b.name, ''),
			COALESCE(b.user_id::text, ''),
			COALESCE(bu.email, ''),
			r.user_id::text,
			COALESCE(ru.email, ''),
			r.reason, r.additional_comments, r.report_status, r.created_at
		FROM business_reports r
		LEFT JOIN business_profiles b ON r.business_id = b.id
		LEFT JOIN users bu ON b.user_id = bu.id
		LEFT JOIN users ru ON r.user_id = ru.id
		WHERE %s
		ORDER BY r.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	reports := []*models.AdminBusinessReportResponse{}
	for rows.Next() {
		report := &models.AdminBusinessReportResponse{}
		err := rows.Scan(
			&report.ID, &report.BusinessID, &report.BusinessName,
			&report.BusinessOwnerID, &report.BusinessOwnerEmail,
			&report.ReporterID, &report.ReporterEmail,
			&report.Reason, &report.AdditionalComments, &report.Status, &report.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		reports = append(reports, report)
	}

	return reports, totalCount, nil
}

func (r *adminRepository) GetBusinessReportByID(ctx context.Context, reportID string) (*models.AdminBusinessReportResponse, error) {
	query := `
		SELECT 
			r.id, r.business_id::text,
			COALESCE(b.name, ''),
			CASE 
				WHEN b.deleted_at IS NOT NULL THEN 'DELETED'
				WHEN b.status = true THEN 'ACTIVE'
				ELSE 'SUSPENDED'
			END,
			COALESCE(b.user_id::text, ''),
			COALESCE(bu.email, ''),
			r.user_id::text,
			COALESCE(ru.email, ''),
			r.reason, r.additional_comments, r.report_status, r.created_at
		FROM business_reports r
		LEFT JOIN business_profiles b ON r.business_id = b.id
		LEFT JOIN users bu ON b.user_id = bu.id
		LEFT JOIN users ru ON r.user_id = ru.id
		WHERE r.id = $1
	`
	report := &models.AdminBusinessReportResponse{}
	err := r.db.Pool.QueryRow(ctx, query, reportID).Scan(
		&report.ID, &report.BusinessID, &report.BusinessName, &report.BusinessStatus,
		&report.BusinessOwnerID, &report.BusinessOwnerEmail,
		&report.ReporterID, &report.ReporterEmail,
		&report.Reason, &report.AdditionalComments, &report.Status, &report.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return report, nil
}

func (r *adminRepository) UpdatePostReportStatus(ctx context.Context, reportID, status string) error {
	query := `UPDATE post_reports SET report_status = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, status, reportID)
	return err
}

func (r *adminRepository) UpdateCommentReportStatus(ctx context.Context, reportID, status string) error {
	query := `UPDATE comment_reports SET report_status = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, status, reportID)
	return err
}

func (r *adminRepository) UpdateUserReportResolved(ctx context.Context, reportID string, resolved bool) error {
	query := `UPDATE user_reports SET resolved = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, resolved, reportID)
	return err
}

func (r *adminRepository) UpdateBusinessReportStatus(ctx context.Context, reportID, status string) error {
	query := `UPDATE business_reports SET report_status = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Pool.Exec(ctx, query, status, reportID)
	return err
}

func (r *adminRepository) GetAllUserIDs(ctx context.Context) ([]string, error) {
	query := `SELECT id FROM users WHERE deleted_at IS NULL`
	rows, err := r.db.Pool.Query(ctx, query)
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
	return ids, nil
}

func (r *adminRepository) GetUserIDsByProvince(ctx context.Context, province string) ([]string, error) {
	// profiles.id IS the user id (1:1 PK == users.id), so the join uses
	// p.id, not p.user_id (no such column exists).
	query := `
		SELECT u.id
		FROM users u
		JOIN profiles p ON u.id = p.id
		WHERE p.province = $1 AND u.deleted_at IS NULL
	`
	rows, err := r.db.Pool.Query(ctx, query, province)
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
	return ids, nil
}

// GetUserIDsByProvinces returns the union of user ids across the given
// provinces. Empty input returns no error and no ids — caller decides
// whether to treat empty selection as "all users" or "no-op".
func (r *adminRepository) GetUserIDsByProvinces(ctx context.Context, provinces []string) ([]string, error) {
	if len(provinces) == 0 {
		return nil, nil
	}
	rows, err := r.db.Pool.Query(ctx, `
		SELECT u.id
		FROM users u
		JOIN profiles p ON u.id = p.id
		WHERE p.province = ANY($1) AND u.deleted_at IS NULL
	`, provinces)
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
	return ids, nil
}

// ListBroadcastHistory groups ADMIN-typed notifications by (title, message,
// truncated-minute, admin_id) so a single fan-out shows as one row.
func (r *adminRepository) ListBroadcastHistory(ctx context.Context, limit int) ([]*models.BroadcastHistoryItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `
		SELECT
			COALESCE(title, '') AS title,
			COALESCE(message, '') AS message,
			date_trunc('minute', MIN(created_at)) AS sent_at,
			COUNT(*) AS recipient_count,
			COUNT(*) FILTER (WHERE read = true) AS read_count,
			MAX((data->>'admin_id')::text) AS admin_id
		FROM notifications
		WHERE type = 'ADMIN'
		GROUP BY title, message, date_trunc('minute', created_at), data->>'admin_id'
		ORDER BY sent_at DESC
		LIMIT $1
	`
	rows, err := r.db.Pool.Query(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]*models.BroadcastHistoryItem, 0)
	for rows.Next() {
		it := &models.BroadcastHistoryItem{}
		var adminID *string
		if err := rows.Scan(&it.Title, &it.Message, &it.SentAt, &it.RecipientCount, &it.ReadCount, &adminID); err != nil {
			return nil, err
		}
		it.AdminID = adminID
		items = append(items, it)
	}
	return items, nil
}

// GetInboxCounts returns pending counts that drive the admin notification
// bell. All sub-queries run in a single round-trip. The trailing
// `newest_at` is GREATEST across MAX(created_at) of every bucket — the
// frontend uses it to decide whether the badge has anything new vs.
// what the admin already acknowledged via the inbox dropdown click.
func (r *adminRepository) GetInboxCounts(ctx context.Context) (*models.AdminInboxCounts, error) {
	c := &models.AdminInboxCounts{}
	query := `
		SELECT
			(SELECT COUNT(*) FROM post_reports WHERE report_status = 'PENDING'),
			(SELECT COUNT(*) FROM comment_reports WHERE report_status = 'PENDING'),
			(SELECT COUNT(*) FROM user_reports WHERE resolved = false),
			(SELECT COUNT(*) FROM business_reports WHERE report_status = 'PENDING'),
			(SELECT COUNT(*) FROM user_feedback WHERE status = 'OPEN'),
			(SELECT COUNT(*) FROM (
				SELECT DISTINCT ON (user_id) user_id, is_from_user
				FROM help_chat_messages
				ORDER BY user_id, created_at DESC
			) t WHERE is_from_user = true),
			GREATEST(
				(SELECT MAX(created_at) FROM post_reports     WHERE report_status = 'PENDING'),
				(SELECT MAX(created_at) FROM comment_reports  WHERE report_status = 'PENDING'),
				(SELECT MAX(created_at) FROM user_reports     WHERE resolved = false),
				(SELECT MAX(created_at) FROM business_reports WHERE report_status = 'PENDING'),
				(SELECT MAX(created_at) FROM user_feedback    WHERE status = 'OPEN'),
				(SELECT MAX(created_at) FROM help_chat_messages WHERE is_from_user = true)
			)
	`
	row := r.db.Pool.QueryRow(ctx, query)
	if err := row.Scan(
		&c.PostReports,
		&c.CommentReports,
		&c.UserReports,
		&c.BusinessReports,
		&c.OpenFeedback,
		&c.UnansweredHelp,
		&c.NewestAt,
	); err != nil {
		return nil, err
	}
	c.Total = c.PostReports + c.CommentReports + c.UserReports + c.BusinessReports + c.OpenFeedback + c.UnansweredHelp
	return c, nil
}

func (r *adminRepository) ListFeedback(ctx context.Context, filter *models.AdminFeedbackFilter) ([]*models.AdminFeedbackResponse, int64, error) {
	limit := 20
	if filter.Limit > 0 && filter.Limit <= 100 {
		limit = filter.Limit
	}
	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	var conditions []string
	var countArgs []interface{}
	argIdx := 1
	if filter.Type != "" {
		conditions = append(conditions, fmt.Sprintf("f.type = $%d", argIdx))
		countArgs = append(countArgs, filter.Type)
		argIdx++
	}
	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("f.status = $%d", argIdx))
		countArgs = append(countArgs, filter.Status)
		argIdx++
	}
	whereClause := "1=1"
	if len(conditions) > 0 {
		whereClause = strings.Join(conditions, " AND ")
	}

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM user_feedback f WHERE %s`, whereClause)
	var totalCount int64
	err := r.db.Pool.QueryRow(ctx, countQuery, countArgs...).Scan(&totalCount)
	if err != nil {
		return nil, 0, err
	}

	args := append(countArgs, limit, offset)
	argIndex := argIdx
	query := fmt.Sprintf(`
		SELECT f.id, f.user_id, COALESCE(u.email, ''), f.rating, f.type, f.message,
		       f.app_version, f.device_info, COALESCE(f.status, 'OPEN'),
		       f.resolved_by::text, f.resolved_at, f.admin_notes, f.created_at
		FROM user_feedback f
		LEFT JOIN users u ON f.user_id = u.id
		WHERE %s
		ORDER BY f.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIndex, argIndex+1)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []*models.AdminFeedbackResponse
	for rows.Next() {
		var f models.AdminFeedbackResponse
		err := rows.Scan(
			&f.ID, &f.UserID, &f.UserEmail, &f.Rating, &f.Type, &f.Message,
			&f.AppVersion, &f.DeviceInfo, &f.Status,
			&f.ResolvedBy, &f.ResolvedAt, &f.AdminNotes, &f.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, &f)
	}
	return items, totalCount, nil
}

func (r *adminRepository) ResolveFeedback(ctx context.Context, feedbackID, adminID, status string, notes *string) error {
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE user_feedback
		SET status = $1, resolved_by = $2, resolved_at = NOW(), admin_notes = $3
		WHERE id = $4
	`, status, adminID, notes, feedbackID)
	return err
}

// (help-center chat for admin was removed; feedback remains the primary channel.)

func (r *adminRepository) GetBusinessAnalytics(ctx context.Context, period string) (*models.BusinessAnalytics, error) {
	analytics := &models.BusinessAnalytics{}
	interval := r.getPeriodInterval(period)

	timeQuery := fmt.Sprintf(`
		SELECT DATE(created_at) as date, COUNT(*) as count
		FROM business_profiles
		WHERE deleted_at IS NULL AND created_at >= CURRENT_DATE - INTERVAL '%s'
		GROUP BY DATE(created_at)
		ORDER BY date
	`, interval)

	rows, err := r.db.Pool.Query(ctx, timeQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var data models.TimeSeriesData
		var date time.Time
		if err := rows.Scan(&date, &data.Count); err != nil {
			return nil, err
		}
		data.Date = date.Format("2006-01-02")
		analytics.NewBusinessesOverTime = append(analytics.NewBusinessesOverTime, data)
	}

	topViewsQuery := `
		SELECT id, name, avatar, total_views
		FROM business_profiles
		WHERE deleted_at IS NULL
		ORDER BY total_views DESC
		LIMIT 10
	`
	viewRows, err := r.db.Pool.Query(ctx, topViewsQuery)
	if err != nil {
		return nil, err
	}
	defer viewRows.Close()
	for viewRows.Next() {
		var item models.BusinessRankItem
		if err := viewRows.Scan(&item.ID, &item.Name, &item.Avatar, &item.Count); err != nil {
			return nil, err
		}
		analytics.TopByViews = append(analytics.TopByViews, item)
	}

	topFollowQuery := `
		SELECT id, name, avatar, total_follow
		FROM business_profiles
		WHERE deleted_at IS NULL
		ORDER BY total_follow DESC
		LIMIT 10
	`
	followRows, err := r.db.Pool.Query(ctx, topFollowQuery)
	if err != nil {
		return nil, err
	}
	defer followRows.Close()
	for followRows.Next() {
		var item models.BusinessRankItem
		if err := followRows.Scan(&item.ID, &item.Name, &item.Avatar, &item.Count); err != nil {
			return nil, err
		}
		analytics.TopByFollowers = append(analytics.TopByFollowers, item)
	}

	totalsQuery := fmt.Sprintf(`
		SELECT
			COUNT(*) as total,
			COUNT(*) FILTER (WHERE status = true) as active,
			COUNT(*) FILTER (WHERE status = false) as pending,
			COUNT(*) FILTER (WHERE created_at >= CURRENT_DATE - INTERVAL '%s') as new_in_period
		FROM business_profiles
		WHERE deleted_at IS NULL
	`, interval)
	err = r.db.Pool.QueryRow(ctx, totalsQuery).Scan(
		&analytics.TotalBusinesses,
		&analytics.ActiveBusinesses,
		&analytics.PendingBusinesses,
		&analytics.NewBusinessesInPeriod,
	)
	if err != nil {
		return nil, err
	}

	return analytics, nil
}

func (r *adminRepository) getPeriodInterval(period string) string {
	switch period {
	case "week":
		return "7 days"
	case "month":
		return "30 days"
	case "year":
		return "365 days"
	default:
		return "30 days"
	}
}

// --- Audit Logs ---

func (r *adminRepository) CreateAuditLog(ctx context.Context, req *models.CreateAuditLogRequest) error {
	var detailsJSON []byte
	var err error
	if req.Details != nil {
		detailsJSON, err = json.Marshal(req.Details)
		if err != nil {
			return err
		}
	}
	var entityID *string
	if req.EntityID != "" {
		entityID = &req.EntityID
	}
	var ipAddress *string
	if req.IPAddress != "" {
		ipAddress = &req.IPAddress
	}
	_, err = r.db.Pool.Exec(ctx, `
		INSERT INTO audit_logs (admin_id, action, entity_type, entity_id, details, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, req.AdminID, req.Action, req.EntityType, entityID, detailsJSON, ipAddress)
	return err
}

func (r *adminRepository) ListAuditLogs(ctx context.Context, filter *models.AuditLogFilter) ([]*models.AuditLog, int64, error) {
	limit := 50
	if filter.Limit > 0 && filter.Limit <= 200 {
		limit = filter.Limit
	}
	page := 1
	if filter.Page > 0 {
		page = filter.Page
	}
	offset := (page - 1) * limit

	var conditions []string
	var args []interface{}
	argIdx := 1

	if filter.AdminID != "" {
		conditions = append(conditions, fmt.Sprintf("l.admin_id = $%d", argIdx))
		args = append(args, filter.AdminID)
		argIdx++
	}
	if filter.Action != "" {
		conditions = append(conditions, fmt.Sprintf("l.action = $%d", argIdx))
		args = append(args, filter.Action)
		argIdx++
	}
	if filter.EntityType != "" {
		conditions = append(conditions, fmt.Sprintf("l.entity_type = $%d", argIdx))
		args = append(args, filter.EntityType)
		argIdx++
	}

	where := "1=1"
	if len(conditions) > 0 {
		where = strings.Join(conditions, " AND ")
	}

	var total int64
	countArgs := make([]interface{}, len(args))
	copy(countArgs, args)
	err := r.db.Pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM audit_logs l WHERE %s`, where), countArgs...).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT l.id, l.admin_id, COALESCE(u.email, ''), l.action, l.entity_type,
		       l.entity_id::text, l.details, l.ip_address, l.created_at
		FROM audit_logs l
		LEFT JOIN users u ON l.admin_id = u.id
		WHERE %s
		ORDER BY l.created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, argIdx, argIdx+1)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []*models.AuditLog
	for rows.Next() {
		var l models.AuditLog
		var detailsRaw []byte
		err := rows.Scan(
			&l.ID, &l.AdminID, &l.AdminEmail, &l.Action, &l.EntityType,
			&l.EntityID, &detailsRaw, &l.IPAddress, &l.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		if detailsRaw != nil {
			_ = json.Unmarshal(detailsRaw, &l.Details)
		}
		items = append(items, &l)
	}
	return items, total, nil
}

// --- Admin Invites ---

func (r *adminRepository) CreateAdminInvite(ctx context.Context, email, token, role, invitedBy string, expiresAt time.Time) error {
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO admin_invites (email, token, role, invited_by, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (token) DO NOTHING
	`, email, token, role, invitedBy, expiresAt)
	return err
}

func (r *adminRepository) ListAdminInvites(ctx context.Context) ([]*models.AdminInvite, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT i.id, i.email, i.role, i.invited_by, COALESCE(u.email, ''), i.expires_at, i.used_at, i.created_at
		FROM admin_invites i
		LEFT JOIN users u ON i.invited_by = u.id
		ORDER BY i.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []*models.AdminInvite
	for rows.Next() {
		var inv models.AdminInvite
		err := rows.Scan(&inv.ID, &inv.Email, &inv.Role, &inv.InvitedByID, &inv.InvitedBy, &inv.ExpiresAt, &inv.UsedAt, &inv.CreatedAt)
		if err != nil {
			return nil, err
		}
		items = append(items, &inv)
	}
	return items, nil
}

func (r *adminRepository) RevokeAdminInvite(ctx context.Context, inviteID string) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM admin_invites WHERE id = $1 AND used_at IS NULL`, inviteID)
	return err
}

func (r *adminRepository) GetAdminInviteByToken(ctx context.Context, token string) (*models.AdminInvite, error) {
	var inv models.AdminInvite
	err := r.db.Pool.QueryRow(ctx, `
		SELECT id, email, role, invited_by, expires_at, used_at, created_at
		FROM admin_invites WHERE token = $1
	`, token).Scan(&inv.ID, &inv.Email, &inv.Role, &inv.InvitedByID, &inv.ExpiresAt, &inv.UsedAt, &inv.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

func (r *adminRepository) UseAdminInvite(ctx context.Context, token string) error {
	_, err := r.db.Pool.Exec(ctx, `UPDATE admin_invites SET used_at = NOW() WHERE token = $1`, token)
	return err
}

func (r *adminRepository) ListAdmins(ctx context.Context) ([]*models.AdminActiveUser, error) {
	rows, err := r.db.Pool.Query(ctx, `
		SELECT id, email, role, created_at FROM users
		WHERE role IN ('admin', 'moderator') AND deleted_at IS NULL
		ORDER BY role, created_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []*models.AdminActiveUser
	for rows.Next() {
		var u models.AdminActiveUser
		err := rows.Scan(&u.ID, &u.Email, &u.Role, &u.CreatedAt)
		if err != nil {
			return nil, err
		}
		items = append(items, &u)
	}
	return items, nil
}

// --- IP Bans ---

func (r *adminRepository) CreateIPBan(ctx context.Context, ipAddress, bannedBy string, reason *string, expiresAt *time.Time) error {
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO ip_bans (ip_address, banned_by, reason, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (ip_address) DO UPDATE SET reason = $3, expires_at = $4, banned_by = $2
	`, ipAddress, bannedBy, reason, expiresAt)
	return err
}

func (r *adminRepository) ListIPBans(ctx context.Context, page, limit int) ([]*models.IPBan, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * limit

	var total int64
	_ = r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM ip_bans`).Scan(&total)

	rows, err := r.db.Pool.Query(ctx, `
		SELECT b.id, b.ip_address, b.reason, COALESCE(u.email, b.banned_by::text), b.expires_at, b.created_at
		FROM ip_bans b LEFT JOIN users u ON b.banned_by = u.id
		ORDER BY b.created_at DESC LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []*models.IPBan
	for rows.Next() {
		var b models.IPBan
		err := rows.Scan(&b.ID, &b.IPAddress, &b.Reason, &b.BannedBy, &b.ExpiresAt, &b.CreatedAt)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, &b)
	}
	return items, total, nil
}

func (r *adminRepository) DeleteIPBan(ctx context.Context, banID string) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM ip_bans WHERE id = $1`, banID)
	return err
}

func (r *adminRepository) IsIPBanned(ctx context.Context, ipAddress string) (bool, error) {
	var exists bool
	err := r.db.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM ip_bans
			WHERE ip_address = $1 AND (expires_at IS NULL OR expires_at > NOW())
		)
	`, ipAddress).Scan(&exists)
	return exists, err
}

// --- Device Bans ---

func (r *adminRepository) CreateDeviceBan(ctx context.Context, deviceID, bannedBy string, reason *string, expiresAt *time.Time) error {
	_, err := r.db.Pool.Exec(ctx, `
		INSERT INTO device_bans (device_id, banned_by, reason, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (device_id) DO UPDATE SET reason = $3, expires_at = $4, banned_by = $2
	`, deviceID, bannedBy, reason, expiresAt)
	return err
}

func (r *adminRepository) ListDeviceBans(ctx context.Context, page, limit int) ([]*models.DeviceBan, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * limit

	var total int64
	_ = r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM device_bans`).Scan(&total)

	rows, err := r.db.Pool.Query(ctx, `
		SELECT b.id, b.device_id, b.reason, COALESCE(u.email, b.banned_by::text), b.expires_at, b.created_at
		FROM device_bans b LEFT JOIN users u ON b.banned_by = u.id
		ORDER BY b.created_at DESC LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []*models.DeviceBan
	for rows.Next() {
		var b models.DeviceBan
		err := rows.Scan(&b.ID, &b.DeviceID, &b.Reason, &b.BannedBy, &b.ExpiresAt, &b.CreatedAt)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, &b)
	}
	return items, total, nil
}

func (r *adminRepository) DeleteDeviceBan(ctx context.Context, banID string) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM device_bans WHERE id = $1`, banID)
	return err
}

func (r *adminRepository) IsDeviceBanned(ctx context.Context, deviceID string) (bool, error) {
	var exists bool
	err := r.db.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM device_bans
			WHERE device_id = $1 AND (expires_at IS NULL OR expires_at > NOW())
		)
	`, deviceID).Scan(&exists)
	return exists, err
}
