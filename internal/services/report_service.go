package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/repositories"
	"github.com/hamsaya/backend/internal/utils"
	"go.uber.org/zap"
)

// Auto-action thresholds. Tunable; deliberately conservative to avoid
// brigading false-positives.
const (
	// autoHidePostThreshold: pending reports needed to soft-hide a post.
	autoHidePostThreshold = 3
	// autoHideCommentThreshold: same for comments.
	autoHideCommentThreshold = 3
)

// ReportService handles report-related business logic
type ReportService struct {
	reportRepo repositories.ReportRepository
	postRepo   repositories.PostRepository
	userRepo   repositories.UserRepository
	validator  *utils.Validator
	logger     *zap.SugaredLogger
}

// NewReportService creates a new report service
func NewReportService(
	reportRepo repositories.ReportRepository,
	postRepo repositories.PostRepository,
	userRepo repositories.UserRepository,
	validator *utils.Validator,
) *ReportService {
	return &ReportService{
		reportRepo: reportRepo,
		postRepo:   postRepo,
		userRepo:   userRepo,
		validator:  validator,
		logger:     utils.GetLogger(),
	}
}

// ReportPost creates a report for a post
func (s *ReportService) ReportPost(ctx context.Context, userID, postID string, req *models.CreatePostReportRequest) error {
	s.logger.Infow("Processing post report request",
		"user_id", userID,
		"post_id", postID,
		"reason", req.Reason,
	)

	// Validate request
	if err := s.validator.Validate(req); err != nil {
		s.logger.Warnw("Post report validation failed", "user_id", userID, "error", err)
		return utils.NewBadRequestError("Invalid request", err)
	}

	// Check if post exists
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		s.logger.Errorw("Failed to find post for reporting", "post_id", postID, "error", err)
		return utils.NewNotFoundError("Post not found", err)
	}
	if post == nil {
		s.logger.Warnw("Post not found for reporting", "post_id", postID)
		return utils.NewNotFoundError("Post not found", nil)
	}

	// Don't allow reporting own posts
	if post.UserID != nil && *post.UserID == userID {
		s.logger.Warnw("User attempted to report own post", "user_id", userID, "post_id", postID)
		return utils.NewBadRequestError("Cannot report your own post", nil)
	}

	// Create report
	report := &models.PostReport{
		UserID:             userID,
		PostID:             postID,
		Reason:             req.Reason,
		AdditionalComments: req.AdditionalComments,
		ReportStatus:       models.ReportStatusPending,
	}

	if err := s.reportRepo.CreatePostReport(ctx, report); err != nil {
		s.logger.Errorw("Failed to create post report", "user_id", userID, "post_id", postID, "error", err)
		return utils.NewInternalServerError("Failed to create report", err)
	}

	s.logger.Infow("Post report created successfully", "user_id", userID, "post_id", postID)

	// Auto-action: when this post crosses [autoHidePostThreshold] pending
	// reports, soft-hide it (status=false). Admin can review + reinstate
	// from the moderation queue. Best-effort — if the count or hide fails
	// we don't bubble that to the reporting user.
	if count, cerr := s.reportRepo.CountPendingPostReports(ctx, postID); cerr == nil &&
		count >= autoHidePostThreshold {
		if herr := s.reportRepo.HidePost(ctx, postID); herr == nil {
			s.logger.Infow("Auto-hid post on report threshold",
				"post_id", postID, "report_count", count, "threshold", autoHidePostThreshold)
		}
	}
	return nil
}

// ReportComment creates a report for a comment
func (s *ReportService) ReportComment(ctx context.Context, userID, commentID string, req *models.CreateCommentReportRequest) error {
	// Validate request
	if err := s.validator.Validate(req); err != nil {
		return utils.NewBadRequestError("Invalid request", err)
	}

	// Create report
	report := &models.CommentReport{
		UserID:             userID,
		CommentID:          commentID,
		Reason:             req.Reason,
		AdditionalComments: req.AdditionalComments,
		ReportStatus:       models.ReportStatusPending,
	}

	if err := s.reportRepo.CreateCommentReport(ctx, report); err != nil {
		return utils.NewInternalServerError("Failed to create report", err)
	}

	if count, cerr := s.reportRepo.CountPendingCommentReports(ctx, commentID); cerr == nil &&
		count >= autoHideCommentThreshold {
		if herr := s.reportRepo.HideComment(ctx, commentID); herr == nil {
			s.logger.Infow("Auto-hid comment on report threshold",
				"comment_id", commentID, "report_count", count, "threshold", autoHideCommentThreshold)
		}
	}
	return nil
}

// ReportUser creates a report for a user
func (s *ReportService) ReportUser(ctx context.Context, reporterID, reportedUserID string, req *models.CreateUserReportRequest) error {
	s.logger.Infow("Processing user report request",
		"reporter_id", reporterID,
		"reported_user_id", reportedUserID,
		"reason", req.Reason,
	)

	// Validate request
	if err := s.validator.Validate(req); err != nil {
		s.logger.Warnw("User report validation failed", "reporter_id", reporterID, "error", err)
		return utils.NewBadRequestError("Invalid request", err)
	}

	// Don't allow reporting yourself
	if reporterID == reportedUserID {
		s.logger.Warnw("User attempted to report themselves", "user_id", reporterID)
		return utils.NewBadRequestError("Cannot report yourself", nil)
	}

	// Check if reported user exists
	user, err := s.userRepo.GetByID(ctx, reportedUserID)
	if err != nil {
		s.logger.Errorw("Failed to find reported user", "user_id", reportedUserID, "error", err)
		return utils.NewNotFoundError("User not found", err)
	}
	if user == nil {
		s.logger.Warnw("Reported user not found", "user_id", reportedUserID)
		return utils.NewNotFoundError("User not found", nil)
	}

	// Create report
	report := &models.UserReport{
		ReportedUser: reportedUserID,
		ReportedByID: reporterID,
		Reason:       req.Reason,
		Description:  req.Description,
		Resolved:     false,
	}

	if err := s.reportRepo.CreateUserReport(ctx, report); err != nil {
		s.logger.Errorw("Failed to create user report", "reporter_id", reporterID, "reported_user_id", reportedUserID, "error", err)
		return utils.NewInternalServerError("Failed to create report", err)
	}

	s.logger.Infow("User report created successfully", "reporter_id", reporterID, "reported_user_id", reportedUserID)
	return nil
}

// ReportBusiness creates a report for a business
func (s *ReportService) ReportBusiness(ctx context.Context, userID, businessID string, req *models.CreateBusinessReportRequest) error {
	// Validate request
	if err := s.validator.Validate(req); err != nil {
		return utils.NewBadRequestError("Invalid request", err)
	}

	// Create report
	report := &models.BusinessReport{
		BusinessID:         businessID,
		UserID:             userID,
		Reason:             req.Reason,
		AdditionalComments: req.AdditionalComments,
		ReportStatus:       models.ReportStatusPending,
	}

	if err := s.reportRepo.CreateBusinessReport(ctx, report); err != nil {
		return utils.NewInternalServerError("Failed to create report", err)
	}

	return nil
}

// ReportChatMessage places a participant-authorized message in the existing user moderation queue.
func (s *ReportService) ReportChatMessage(ctx context.Context, reporterID string, message *models.Message, reason string) error {
	switch reason {
	case "spam_or_scam", "harassment", "other":
	default:
		return utils.NewBadRequestError("Invalid report reason", nil)
	}
	description := fmt.Sprintf("Chat message %s (%s)", message.ID, message.MessageType)
	if message.MessageType == models.MessageTypeText && message.Content != nil {
		excerpt := []rune(strings.TrimSpace(*message.Content))
		if len(excerpt) > 350 {
			excerpt = append(excerpt[:350], '…')
		}
		if len(excerpt) > 0 {
			description += "\n\n" + string(excerpt)
		}
	}
	if err := s.reportRepo.CreateUserReport(ctx, &models.UserReport{
		ReportedUser: message.SenderID,
		ReportedByID: reporterID,
		Reason:       "Chat message: " + reason,
		Description:  &description,
		MessageID:    &message.ID,
	}); err != nil {
		return utils.NewInternalError("Failed to create message report", err)
	}
	return nil
}

// PostReportsResult holds paginated post report results.
type PostReportsResult struct {
	Reports    interface{}
	TotalCount int
	Page       int
	Limit      int
}

// ListPostReports returns a paginated list of post reports.
func (s *ReportService) ListPostReports(ctx context.Context, page, limit int) (*PostReportsResult, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit

	reports, total, err := s.reportRepo.ListPostReports(ctx, limit, offset)
	if err != nil {
		return nil, utils.NewInternalServerError("Failed to list post reports", err)
	}

	return &PostReportsResult{
		Reports:    reports,
		TotalCount: total,
		Page:       page,
		Limit:      limit,
	}, nil
}

// UpdatePostReportStatus updates the status of a post report.
func (s *ReportService) UpdatePostReportStatus(ctx context.Context, reportID string, status models.ReportStatus) error {
	switch status {
	case models.ReportStatusPending, models.ReportStatusReviewing, models.ReportStatusResolved, models.ReportStatusRejected:
		// valid
	default:
		return utils.NewBadRequestError("Invalid report status", nil)
	}

	if err := s.reportRepo.UpdatePostReportStatus(ctx, reportID, status); err != nil {
		return utils.NewNotFoundError("Report not found", err)
	}
	return nil
}

// GetPostReport retrieves a single post report by ID.
func (s *ReportService) GetPostReport(ctx context.Context, reportID string) (*models.PostReport, error) {
	report, err := s.reportRepo.GetPostReport(ctx, reportID)
	if err != nil {
		return nil, utils.NewNotFoundError("Report not found", err)
	}
	return report, nil
}

// ListCommentReports returns a paginated list of comment reports.
func (s *ReportService) ListCommentReports(ctx context.Context, page, limit int) (*PostReportsResult, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit
	reports, total, err := s.reportRepo.ListCommentReports(ctx, limit, offset)
	if err != nil {
		return nil, utils.NewInternalServerError("Failed to list comment reports", err)
	}
	return &PostReportsResult{Reports: reports, TotalCount: total, Page: page, Limit: limit}, nil
}

// ListUserReports returns a paginated list of user reports.
func (s *ReportService) ListUserReports(ctx context.Context, page, limit int) (*PostReportsResult, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit
	reports, total, err := s.reportRepo.ListUserReports(ctx, limit, offset)
	if err != nil {
		return nil, utils.NewInternalServerError("Failed to list user reports", err)
	}
	return &PostReportsResult{Reports: reports, TotalCount: total, Page: page, Limit: limit}, nil
}

// ListBusinessReports returns a paginated list of business reports.
func (s *ReportService) ListBusinessReports(ctx context.Context, page, limit int) (*PostReportsResult, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit
	reports, total, err := s.reportRepo.ListBusinessReports(ctx, limit, offset)
	if err != nil {
		return nil, utils.NewInternalServerError("Failed to list business reports", err)
	}
	return &PostReportsResult{Reports: reports, TotalCount: total, Page: page, Limit: limit}, nil
}

// UpdateCommentReportStatus updates the status of a comment report.
func (s *ReportService) UpdateCommentReportStatus(ctx context.Context, reportID string, status models.ReportStatus) error {
	switch status {
	case models.ReportStatusPending, models.ReportStatusReviewing, models.ReportStatusResolved, models.ReportStatusRejected:
	default:
		return utils.NewBadRequestError("Invalid report status", nil)
	}
	if err := s.reportRepo.UpdateCommentReportStatus(ctx, reportID, status); err != nil {
		return utils.NewNotFoundError("Report not found", err)
	}
	return nil
}

// UpdateUserReportStatus updates the resolved flag of a user report.
func (s *ReportService) UpdateUserReportStatus(ctx context.Context, reportID string, resolved bool) error {
	if err := s.reportRepo.UpdateUserReportResolved(ctx, reportID, resolved); err != nil {
		return utils.NewNotFoundError("Report not found", err)
	}
	return nil
}

// UpdateBusinessReportStatus updates the status of a business report.
func (s *ReportService) UpdateBusinessReportStatus(ctx context.Context, reportID string, status models.ReportStatus) error {
	switch status {
	case models.ReportStatusPending, models.ReportStatusReviewing, models.ReportStatusResolved, models.ReportStatusRejected:
	default:
		return utils.NewBadRequestError("Invalid report status", nil)
	}
	if err := s.reportRepo.UpdateBusinessReportStatus(ctx, reportID, status); err != nil {
		return utils.NewNotFoundError("Report not found", err)
	}
	return nil
}

// GetCommentReport retrieves a single comment report by ID.
func (s *ReportService) GetCommentReport(ctx context.Context, reportID string) (*models.CommentReport, error) {
	report, err := s.reportRepo.GetCommentReport(ctx, reportID)
	if err != nil {
		return nil, utils.NewNotFoundError("Report not found", err)
	}
	return report, nil
}

// GetUserReport retrieves a single user report by ID.
func (s *ReportService) GetUserReport(ctx context.Context, reportID string) (*models.UserReport, error) {
	report, err := s.reportRepo.GetUserReport(ctx, reportID)
	if err != nil {
		return nil, utils.NewNotFoundError("Report not found", err)
	}
	return report, nil
}

// GetBusinessReport retrieves a single business report by ID.
func (s *ReportService) GetBusinessReport(ctx context.Context, reportID string) (*models.BusinessReport, error) {
	report, err := s.reportRepo.GetBusinessReport(ctx, reportID)
	if err != nil {
		return nil, utils.NewNotFoundError("Report not found", err)
	}
	return report, nil
}
