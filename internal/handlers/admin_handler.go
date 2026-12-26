package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hamsaya/backend/internal/middleware"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/services"
	"github.com/hamsaya/backend/internal/utils"
	"go.uber.org/zap"
)

// AdminHandler handles admin-related HTTP requests
type AdminHandler struct {
	adminService *services.AdminService
	mfaService   *services.MFAService
	authService  *services.AuthService
	validator    *utils.Validator
	logger       *zap.Logger
}

// NewAdminHandler creates a new admin handler
func NewAdminHandler(
	adminService *services.AdminService,
	mfaService *services.MFAService,
	authService *services.AuthService,
	validator *utils.Validator,
	logger *zap.Logger,
) *AdminHandler {
	return &AdminHandler{
		adminService: adminService,
		mfaService:   mfaService,
		authService:  authService,
		validator:    validator,
		logger:       logger,
	}
}

// GetDashboardStats godoc
// @Summary Get dashboard statistics
// @Description Get aggregate statistics for the admin dashboard
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.Response{data=models.DashboardStats}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/stats [get]
func (h *AdminHandler) GetDashboardStats(c *gin.Context) {
	stats, err := h.adminService.GetDashboardStats(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Dashboard stats retrieved successfully", stats)
}

// GetUserAnalytics godoc
// @Summary Get user analytics
// @Description Get user growth and activity analytics
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param period query string false "Period (week, month, year)" default(month)
// @Success 200 {object} utils.Response{data=models.UserAnalytics}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/analytics/users [get]
func (h *AdminHandler) GetUserAnalytics(c *gin.Context) {
	period := c.DefaultQuery("period", "month")
	
	analytics, err := h.adminService.GetUserAnalytics(c.Request.Context(), period)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User analytics retrieved successfully", analytics)
}

// GetPostAnalytics godoc
// @Summary Get post analytics
// @Description Get post activity analytics
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param period query string false "Period (week, month, year)" default(month)
// @Success 200 {object} utils.Response{data=models.PostAnalytics}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/analytics/posts [get]
func (h *AdminHandler) GetPostAnalytics(c *gin.Context) {
	period := c.DefaultQuery("period", "month")
	
	analytics, err := h.adminService.GetPostAnalytics(c.Request.Context(), period)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post analytics retrieved successfully", analytics)
}

// GetEngagementAnalytics godoc
// @Summary Get engagement analytics
// @Description Get engagement metrics (likes, comments, shares)
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param period query string false "Period (week, month, year)" default(month)
// @Success 200 {object} utils.Response{data=models.EngagementAnalytics}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/analytics/engagement [get]
func (h *AdminHandler) GetEngagementAnalytics(c *gin.Context) {
	period := c.DefaultQuery("period", "month")

	analytics, err := h.adminService.GetEngagementAnalytics(c.Request.Context(), period)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Engagement analytics retrieved successfully", analytics)
}

// GetBusinessAnalytics godoc
// @Summary Get business analytics
// @Description Get business growth and ranking analytics
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param period query string false "Period (week, month, year)" default(month)
// @Success 200 {object} utils.Response{data=models.BusinessAnalytics}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/analytics/businesses [get]
func (h *AdminHandler) GetBusinessAnalytics(c *gin.Context) {
	period := c.DefaultQuery("period", "month")

	analytics, err := h.adminService.GetBusinessAnalytics(c.Request.Context(), period)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Business analytics retrieved successfully", analytics)
}

// ListUsers godoc
// @Summary List users
// @Description List users with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param search query string false "Search by email or name"
// @Param role query string false "Filter by role (user, admin, moderator)"
// @Param status query string false "Filter by status (active, suspended)"
// @Param province query string false "Filter by province"
// @Param sort_by query string false "Sort by (created_at, email, name)"
// @Param sort_dir query string false "Sort direction (asc, desc)"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/users [get]
// GetRevenueSummary godoc
// @Summary Revenue summary
// @Description Aggregates the credit ledger over a time window (24h, 7d, 30d, 90d, all).
// @Tags admin
// @Produce json
// @Param period query string false "Time window (default 30d)"
// @Security BearerAuth
// @Success 200 {object} utils.Response{data=models.AdminRevenueSummary}
// @Router /admin/revenue [get]
func (h *AdminHandler) GetRevenueSummary(c *gin.Context) {
	period := c.DefaultQuery("period", "30d")
	summary, err := h.adminService.GetRevenueSummary(c.Request.Context(), period)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Revenue summary retrieved successfully", summary)
}

// GetTopContent godoc
// @Summary Top-engaging posts
// @Description Lists posts ordered by engagement metric within the time window.
// @Tags admin
// @Produce json
// @Param period query string false "Time window: 24h | 7d | 30d | 90d | all (default 7d)"
// @Param metric query string false "Ranking metric: likes | comments | shares (default likes)"
// @Param limit  query int    false "Max rows returned (default 20, max 100)"
// @Security BearerAuth
// @Success 200 {object} utils.Response{data=[]models.AdminTopContentItem}
// @Router /admin/top-content [get]
func (h *AdminHandler) GetTopContent(c *gin.Context) {
	period := c.DefaultQuery("period", "7d")
	metric := c.DefaultQuery("metric", "likes")
	limit := 20
	if l := c.Query("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil {
			limit = v
		}
	}
	items, err := h.adminService.GetTopContent(c.Request.Context(), period, metric, limit)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Top content retrieved successfully", items)
}

// GetUserProvinceStats godoc
// @Summary List per-province user totals
// @Description Returns one row per province with the number of users whose
// profile.province matches. Rows with empty/null province are excluded.
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.Response{data=[]models.AdminProvinceUserCount}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/users/province-stats [get]
func (h *AdminHandler) GetUserProvinceStats(c *gin.Context) {
	stats, err := h.adminService.GetUserProvinceStats(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Province user counts retrieved successfully", stats)
}

func (h *AdminHandler) ListUsers(c *gin.Context) {
	var filter models.AdminUserFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListUsers(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Users retrieved successfully", result)
}

// GetUser godoc
// @Summary Get user details
// @Description Get a user's full details including posts and businesses
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param user_id path string true "User ID"
// @Success 200 {object} utils.Response{data=models.AdminUserDetailResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/users/{user_id} [get]
func (h *AdminHandler) GetUser(c *gin.Context) {
	userID := c.Param("user_id")
	
	user, err := h.adminService.GetUserDetail(c.Request.Context(), userID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User retrieved successfully", user)
}

// SuspendUser godoc
// @Summary Suspend a user
// @Description Suspend a user for a specified number of days
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param user_id path string true "User ID"
// @Param request body models.SuspendUserRequest true "Suspension details"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/users/{user_id}/suspend [post]
func (h *AdminHandler) SuspendUser(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	
	var req models.SuspendUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	if err := h.validator.Validate(&req); err != nil {
		utils.SendBadRequest(c, err.Error(), err)
		return
	}
	
	err := h.adminService.SuspendUser(c.Request.Context(), userID, req.Days, req.Reason, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User suspended successfully", nil)
}

// UnsuspendUser godoc
// @Summary Unsuspend a user
// @Description Remove suspension from a user
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param user_id path string true "User ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/users/{user_id}/unsuspend [post]
func (h *AdminHandler) UnsuspendUser(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	
	err := h.adminService.UnsuspendUser(c.Request.Context(), userID, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User unsuspended successfully", nil)
}

// UpdateUserRole godoc
// @Summary Update user role
// @Description Update a user's role
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param user_id path string true "User ID"
// @Param request body models.UpdateUserRoleRequest true "Role update"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/users/{user_id}/role [put]
func (h *AdminHandler) UpdateUserRole(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	
	var req models.UpdateUserRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	err := h.adminService.UpdateUserRole(c.Request.Context(), userID, req.Role, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User role updated successfully", nil)
}

// DeleteUser godoc
// @Summary Delete a user
// @Description Soft delete a user
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param user_id path string true "User ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// RateLimitOverridesList returns every active per-user rate-limit
// override.
// @Router /admin/rate-limit-overrides [get]
func (h *AdminHandler) RateLimitOverridesList(c *gin.Context) {
	rows, err := h.adminService.ListRateLimitOverrides(c.Request.Context())
	if err != nil {
		utils.SendError(c, http.StatusInternalServerError, "Query failed", err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "ok", gin.H{"overrides": rows})
}

// SetRateLimitOverride upserts a per-user rate-limit override.
// @Router /admin/users/{user_id}/rate-limit [put]
func (h *AdminHandler) SetRateLimitOverride(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	var body struct {
		RequestsPerHour int    `json:"requests_per_hour" binding:"min=0"`
		Reason          string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid body", err)
		return
	}
	if err := h.adminService.SetRateLimitOverride(c.Request.Context(), userID, body.RequestsPerHour, body.Reason, adminID); err != nil {
		utils.SendError(c, http.StatusInternalServerError, "Failed", err)
		return
	}
	_ = h.adminService.LogAuditAction(c.Request.Context(), adminID, "set_rate_limit_override",
		"user", userID, map[string]interface{}{"requests_per_hour": body.RequestsPerHour, "reason": body.Reason}, c.ClientIP())
	utils.SendSuccess(c, http.StatusOK, "Override set", nil)
}

// DeleteRateLimitOverride drops the override; the user returns to the
// global default cap.
// @Router /admin/users/{user_id}/rate-limit [delete]
func (h *AdminHandler) DeleteRateLimitOverride(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	if err := h.adminService.DeleteRateLimitOverride(c.Request.Context(), userID); err != nil {
		utils.SendError(c, http.StatusInternalServerError, "Failed", err)
		return
	}
	_ = h.adminService.LogAuditAction(c.Request.Context(), adminID, "delete_rate_limit_override", "user", userID, nil, c.ClientIP())
	utils.SendSuccess(c, http.StatusOK, "Override removed", nil)
}

// UserSessionsList returns every non-revoked session for the given user
// for the per-user activity timeline on the admin user-detail page.
// @Router /admin/users/{user_id}/sessions [get]
func (h *AdminHandler) UserSessionsList(c *gin.Context) {
	userID := c.Param("user_id")
	rows, err := h.adminService.ListUserSessions(c.Request.Context(), userID, 100)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "ok", gin.H{"sessions": rows})
}

// SetUserVerification overrides email_verified / phone_verified flags for
// a user. Admin can use this to unblock onboarding when a user lost
// access to their email or phone. Audit-logged.
// @Router /admin/users/{user_id}/verification [patch]
func (h *AdminHandler) SetUserVerification(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)

	var body struct {
		EmailVerified *bool `json:"email_verified"`
		PhoneVerified *bool `json:"phone_verified"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid body", err)
		return
	}
	if body.EmailVerified == nil && body.PhoneVerified == nil {
		utils.SendError(c, http.StatusBadRequest, "Provide email_verified and/or phone_verified", utils.ErrValidation)
		return
	}
	if err := h.adminService.SetUserVerification(c.Request.Context(), userID, body.EmailVerified, body.PhoneVerified); err != nil {
		h.handleError(c, err)
		return
	}
	details := map[string]interface{}{}
	if body.EmailVerified != nil {
		details["email_verified"] = *body.EmailVerified
	}
	if body.PhoneVerified != nil {
		details["phone_verified"] = *body.PhoneVerified
	}
	_ = h.adminService.LogAuditAction(c.Request.Context(), adminID, "override_verification", "user", userID, details, c.ClientIP())
	utils.SendSuccess(c, http.StatusOK, "Verification updated", nil)
}

// SetUserShadowban toggles shadowban on a user. Audit-logged.
// @Router /admin/users/{user_id}/shadowban [post]
func (h *AdminHandler) SetUserShadowban(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	var body struct {
		Enabled bool   `json:"enabled"`
		Reason  string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid body", err)
		return
	}
	if err := h.adminService.SetShadowban(c.Request.Context(), userID, body.Enabled, adminID, body.Reason); err != nil {
		utils.SendError(c, http.StatusInternalServerError, "Failed", err)
		return
	}
	action := "shadowban_user"
	if !body.Enabled {
		action = "unshadowban_user"
	}
	_ = h.adminService.LogAuditAction(c.Request.Context(), adminID, action, "user", userID,
		map[string]interface{}{"reason": body.Reason}, c.ClientIP())
	utils.SendSuccess(c, http.StatusOK, "Shadowban updated", nil)
}

// ForceLogoutUser revokes every active session for the target user. Used
// when an admin needs to kill a compromised account or boot a session
// from a stolen device. Audit-logged.
// @Router /admin/users/{user_id}/logout-all [post]
func (h *AdminHandler) ForceLogoutUser(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	if h.authService == nil {
		utils.SendError(c, http.StatusInternalServerError, "Auth service unavailable", nil)
		return
	}
	if err := h.authService.LogoutAll(c.Request.Context(), userID); err != nil {
		h.handleError(c, err)
		return
	}
	h.logger.Info("Admin force-logout",
		zap.String("user_id", userID),
		zap.String("admin_id", adminID),
	)
	if err := h.adminService.LogAuditAction(c.Request.Context(), adminID, "force_logout_user", "user", userID, nil, c.ClientIP()); err != nil {
		h.logger.Warn("audit log failed", zap.Error(err))
	}
	utils.SendSuccess(c, http.StatusOK, "All sessions revoked", nil)
}

// @Router /admin/users/{user_id} [delete]
// ForceDisableUserMFA admin-resets a user's MFA. Used to unlock users who
// lost their authenticator. No password required (admin authority is enough).
func (h *AdminHandler) ForceDisableUserMFA(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	if h.mfaService == nil {
		utils.SendError(c, http.StatusInternalServerError, "MFA service unavailable", nil)
		return
	}
	if err := h.mfaService.ForceDisableMFA(c.Request.Context(), userID); err != nil {
		h.handleError(c, err)
		return
	}
	h.logger.Info("MFA force-disabled by admin",
		zap.String("user_id", userID),
		zap.String("admin_id", adminID),
	)
	utils.SendSuccess(c, http.StatusOK, "MFA reset", nil)
}

func (h *AdminHandler) DeleteUser(c *gin.Context) {
	userID := c.Param("user_id")
	adminID, _ := middleware.GetUserID(c)
	
	err := h.adminService.DeleteUser(c.Request.Context(), userID, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User deleted successfully", nil)
}

// ListAllPosts godoc
// @Summary List all posts
// @Description List posts with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param search query string false "Search by title or description"
// @Param type query string false "Filter by type (FEED, EVENT, SELL, PULL)"
// @Param status query string false "Filter by status"
// @Param user_id query string false "Filter by user ID"
// @Param reported query bool false "Filter reported posts"
// @Param sort_by query string false "Sort by"
// @Param sort_dir query string false "Sort direction (asc, desc)"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/posts [get]
func (h *AdminHandler) ListAllPosts(c *gin.Context) {
	var filter models.AdminPostFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListPosts(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Posts retrieved successfully", result)
}

// GetPostDetail godoc
// @Summary Get post details
// @Description Get full post details including attachments and comments
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response{data=models.AdminPostDetailResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/posts/{post_id} [get]
func (h *AdminHandler) GetPostDetail(c *gin.Context) {
	postID := c.Param("post_id")

	post, err := h.adminService.GetPostDetail(c.Request.Context(), postID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post detail retrieved successfully", post)
}

// UpdatePostStatus godoc
// @Summary Update post status
// @Description Update a post's status
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Param request body models.UpdatePostStatusRequest true "Status update"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/posts/{post_id}/status [put]
func (h *AdminHandler) UpdatePostStatus(c *gin.Context) {
	postID := c.Param("post_id")
	adminID, _ := middleware.GetUserID(c)
	
	var req models.UpdatePostStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	err := h.adminService.UpdatePostStatus(c.Request.Context(), postID, req.Status, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post status updated successfully", nil)
}

// UpdatePost godoc
// @Summary Edit a post (admin override)
// @Description Apply partial updates to a post — description, title,
// is_promoted, sell fields, etc. Status changes still go through the
// dedicated /status endpoint, but this endpoint also accepts ACTIVE/HIDDEN
// for convenience.
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Param request body models.AdminUpdatePostRequest true "Fields to change"
// @Success 200 {object} utils.Response
// @Router /admin/posts/{post_id} [patch]
func (h *AdminHandler) UpdatePost(c *gin.Context) {
	postID := c.Param("post_id")
	adminID, _ := middleware.GetUserID(c)

	var req models.AdminUpdatePostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	if err := h.validator.Validate(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, err.Error(), utils.ErrValidation)
		return
	}

	if err := h.adminService.UpdatePost(c.Request.Context(), postID, adminID, &req); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post updated", nil)
}

// DeletePost godoc
// @Summary Delete a post
// @Description Soft delete a post
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/posts/{post_id} [delete]
func (h *AdminHandler) DeletePost(c *gin.Context) {
	postID := c.Param("post_id")
	adminID, _ := middleware.GetUserID(c)
	
	err := h.adminService.DeletePost(c.Request.Context(), postID, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post deleted successfully", nil)
}

// ListAllComments godoc
// @Summary List all comments
// @Description List comments with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param search query string false "Search by content"
// @Param post_id query string false "Filter by post ID"
// @Param user_id query string false "Filter by user ID"
// @Param reported query bool false "Filter reported comments"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/comments [get]
func (h *AdminHandler) ListAllComments(c *gin.Context) {
	var filter models.AdminCommentFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}

	result, err := h.adminService.ListComments(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comments retrieved successfully", result)
}

// GetComment godoc
// @Summary Get comment by ID
// @Description Get a single comment with details (includes soft-deleted)
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param comment_id path string true "Comment ID"
// @Success 200 {object} utils.Response{data=models.AdminCommentDetailResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /admin/comments/{comment_id} [get]
func (h *AdminHandler) GetComment(c *gin.Context) {
	commentID := c.Param("comment_id")
	if commentID == "" {
		utils.SendBadRequest(c, "Comment ID is required", nil)
		return
	}
	comment, err := h.adminService.GetComment(c.Request.Context(), commentID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comment retrieved successfully", comment)
}

// UpdateCommentContent edits a comment's text. Useful for fixing offensive
// content in-place without a full delete (preserves thread context).
func (h *AdminHandler) UpdateCommentContent(c *gin.Context) {
	commentID := c.Param("comment_id")
	adminID, _ := middleware.GetUserID(c)

	var body struct {
		Content string `json:"content" binding:"required,min=1,max=10000"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.SendBadRequest(c, "content is required", err)
		return
	}

	if err := h.adminService.UpdateCommentContent(c.Request.Context(), commentID, body.Content, adminID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comment updated", nil)
}

// DeleteComment godoc
// @Summary Delete a comment
// @Description Soft delete a comment
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param comment_id path string true "Comment ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/comments/{comment_id} [delete]
func (h *AdminHandler) DeleteComment(c *gin.Context) {
	commentID := c.Param("comment_id")
	adminID, _ := middleware.GetUserID(c)
	
	err := h.adminService.DeleteComment(c.Request.Context(), commentID, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comment deleted successfully", nil)
}

// RestoreComment godoc
// @Summary Restore (unhide) a comment
// @Description Clears soft-delete on a comment so it is visible again
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param comment_id path string true "Comment ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/comments/{comment_id}/restore [put]
func (h *AdminHandler) RestoreComment(c *gin.Context) {
	commentID := c.Param("comment_id")
	adminID, _ := middleware.GetUserID(c)

	err := h.adminService.RestoreComment(c.Request.Context(), commentID, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comment restored successfully", nil)
}

// ListPostReports godoc
// @Summary List post reports
// @Description List post reports with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param status query string false "Filter by status (PENDING, REVIEWING, RESOLVED, REJECTED)"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/reports/posts [get]
func (h *AdminHandler) ListPostReports(c *gin.Context) {
	var filter models.AdminReportFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListPostReports(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post reports retrieved successfully", result)
}

// GetPostReport godoc
// @Summary Get post report by ID
// @Description Get a single post report by ID
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param report_id path string true "Report ID"
// @Success 200 {object} utils.Response{data=models.AdminPostReportResponse}
// @Failure 404 {object} utils.Response
// @Router /admin/reports/posts/{report_id} [get]
func (h *AdminHandler) GetPostReport(c *gin.Context) {
	reportID := c.Param("report_id")
	if reportID == "" {
		utils.SendBadRequest(c, "Report ID is required", nil)
		return
	}
	if _, err := uuid.Parse(reportID); err != nil {
		utils.SendBadRequest(c, "Invalid report ID format", err)
		return
	}
	report, err := h.adminService.GetPostReport(c.Request.Context(), reportID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post report retrieved successfully", report)
}

// ListCommentReports godoc
// @Summary List comment reports
// @Description List comment reports with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param status query string false "Filter by status (PENDING, REVIEWING, RESOLVED, REJECTED)"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/reports/comments [get]
func (h *AdminHandler) ListCommentReports(c *gin.Context) {
	var filter models.AdminReportFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListCommentReports(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comment reports retrieved successfully", result)
}

// GetCommentReport godoc
// @Summary Get comment report by ID
// @Description Get a single comment report by ID
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param report_id path string true "Report ID"
// @Success 200 {object} utils.Response{data=models.AdminCommentReportResponse}
// @Failure 404 {object} utils.Response
// @Router /admin/reports/comments/{report_id} [get]
func (h *AdminHandler) GetCommentReport(c *gin.Context) {
	reportID := c.Param("report_id")
	if reportID == "" {
		utils.SendBadRequest(c, "Report ID is required", nil)
		return
	}
	report, err := h.adminService.GetCommentReport(c.Request.Context(), reportID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Comment report retrieved successfully", report)
}

// ListUserReports godoc
// @Summary List user reports
// @Description List user reports with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param status query string false "Filter by status (PENDING, RESOLVED)"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/reports/users [get]
func (h *AdminHandler) ListUserReports(c *gin.Context) {
	var filter models.AdminReportFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListUserReports(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User reports retrieved successfully", result)
}

// GetUserReport godoc
// @Summary Get user report by ID
// @Description Get a single user report by ID
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param report_id path string true "Report ID"
// @Success 200 {object} utils.Response{data=models.AdminUserReportResponse}
// @Failure 404 {object} utils.Response
// @Router /admin/reports/users/{report_id} [get]
func (h *AdminHandler) GetUserReport(c *gin.Context) {
	reportID := c.Param("report_id")
	if reportID == "" {
		utils.SendBadRequest(c, "Report ID is required", nil)
		return
	}
	report, err := h.adminService.GetUserReport(c.Request.Context(), reportID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "User report retrieved successfully", report)
}

// ListBusinessReports godoc
// @Summary List business reports
// @Description List business reports with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param status query string false "Filter by status (PENDING, REVIEWING, RESOLVED, REJECTED)"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/reports/businesses [get]
func (h *AdminHandler) ListBusinessReports(c *gin.Context) {
	var filter models.AdminReportFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListBusinessReports(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Business reports retrieved successfully", result)
}

// GetBusinessReport godoc
// @Summary Get business report by ID
// @Description Get a single business report by ID
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param report_id path string true "Report ID"
// @Success 200 {object} utils.Response{data=models.AdminBusinessReportResponse}
// @Failure 404 {object} utils.Response
// @Router /admin/reports/businesses/{report_id} [get]
func (h *AdminHandler) GetBusinessReport(c *gin.Context) {
	reportID := c.Param("report_id")
	if reportID == "" {
		utils.SendBadRequest(c, "Report ID is required", nil)
		return
	}
	report, err := h.adminService.GetBusinessReport(c.Request.Context(), reportID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Business report retrieved successfully", report)
}

// UpdateReportStatus godoc
// @Summary Update report status
// @Description Update a report's status
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param report_type path string true "Report type (posts, comments, users, businesses)"
// @Param report_id path string true "Report ID"
// @Param request body models.UpdateReportStatusRequest true "Status update"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/reports/{report_type}/{report_id}/status [put]
func (h *AdminHandler) UpdateReportStatus(c *gin.Context) {
	reportType := c.Param("report_type")
	reportID := c.Param("report_id")
	adminID, _ := middleware.GetUserID(c)
	
	var req models.AdminReportStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	err := h.adminService.UpdateReportStatus(c.Request.Context(), reportType, reportID, req.Status, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Report status updated successfully", nil)
}

// ListFeedback godoc
// @Summary List user feedback
// @Description List all user feedback with pagination and optional type filter
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Param type query string false "Filter by type (GENERAL, BUG, FEATURE, IMPROVEMENT)"
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/feedback [get]
func (h *AdminHandler) ListFeedback(c *gin.Context) {
	var filter models.AdminFeedbackFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	result, err := h.adminService.ListFeedback(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Feedback retrieved successfully", result)
}

// ListAllBusinesses godoc
// @Summary List all businesses
// @Description List businesses with filtering and pagination
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param search query string false "Search by name"
// @Param status query string false "Filter by status"
// @Param province query string false "Filter by province"
// @Param page query int false "Page number" default(1)
// @Param limit query int false "Items per page" default(20)
// @Success 200 {object} utils.Response{data=models.PaginatedResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/businesses [get]
func (h *AdminHandler) ListAllBusinesses(c *gin.Context) {
	var filter models.AdminBusinessFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	
	result, err := h.adminService.ListBusinesses(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Businesses retrieved successfully", result)
}

// GetBusinessDetail godoc
// @Summary Get business details
// @Description Get full business details including posts, hours, and gallery
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param business_id path string true "Business ID"
// @Success 200 {object} utils.Response{data=models.AdminBusinessDetailResponse}
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/businesses/{business_id} [get]
func (h *AdminHandler) GetBusinessDetail(c *gin.Context) {
	businessID := c.Param("business_id")

	business, err := h.adminService.GetBusinessDetail(c.Request.Context(), businessID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Business detail retrieved successfully", business)
}

// UpdateBusinessStatus godoc
// @Summary Update business status
// @Description Update a business's status
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param business_id path string true "Business ID"
// @Param request body models.UpdateBusinessStatusRequest true "Status update"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/businesses/{business_id}/status [put]
func (h *AdminHandler) UpdateBusinessStatus(c *gin.Context) {
	businessID := c.Param("business_id")
	adminID, _ := middleware.GetUserID(c)
	
	var req models.UpdateBusinessStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	err := h.adminService.UpdateBusinessStatus(c.Request.Context(), businessID, req.Status, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Business status updated successfully", nil)
}

// DeleteBusiness godoc
// @Summary Delete a business
// @Description Soft delete a business
// @Tags admin
// @Produce json
// @Security BearerAuth
// @Param business_id path string true "Business ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/businesses/{business_id} [delete]
func (h *AdminHandler) DeleteBusiness(c *gin.Context) {
	businessID := c.Param("business_id")
	adminID, _ := middleware.GetUserID(c)
	
	err := h.adminService.DeleteBusiness(c.Request.Context(), businessID, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Business deleted successfully", nil)
}

// BroadcastNotification godoc
// @Summary Broadcast notification
// @Description Send a notification to multiple users
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body models.BroadcastNotificationRequest true "Notification details"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/notifications/broadcast [post]
func (h *AdminHandler) BroadcastNotification(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	
	var req models.BroadcastNotificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	if err := h.validator.Validate(&req); err != nil {
		utils.SendBadRequest(c, err.Error(), err)
		return
	}
	if len(req.UserIDs) > 0 {
		value, _ := c.Get("admin_user")
		user, valid := value.(*models.User)
		if !valid || !user.IsSuperAdmin() || !middleware.AllowsCustomAdminPermission(c, "NOTIFICATIONS_TARGETED") {
			utils.SendForbidden(c, "Targeted notification permission required", utils.ErrForbidden)
			return
		}
	} else if (len(req.Provinces) > 0 || req.Province != nil) && !middleware.AllowsCustomAdminPermission(c, "NOTIFICATIONS_PROVINCE") {
		utils.SendForbidden(c, "Province notification permission required", utils.ErrForbidden)
		return
	}
	
	err := h.adminService.BroadcastNotification(c.Request.Context(), &req, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Notification sent successfully", nil)
}

// SendTargetedNotification godoc
// @Summary Send targeted notification
// @Description Send a notification to specific users
// @Tags admin
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body models.BroadcastNotificationRequest true "Notification details"
// @Success 200 {object} utils.Response
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /admin/notifications/send [post]
func (h *AdminHandler) SendTargetedNotification(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	
	var req models.BroadcastNotificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	
	if len(req.UserIDs) == 0 {
		utils.SendBadRequest(c, "user_ids is required for targeted notifications", nil)
		return
	}
	
	err := h.adminService.BroadcastNotification(c.Request.Context(), &req, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Notification sent successfully", nil)
}

func (h *AdminHandler) handleError(c *gin.Context, err error) {
	if appErr, ok := err.(*utils.AppError); ok {
		utils.SendError(c, appErr.Code, appErr.Message, appErr.Err)
		return
	}
	h.logger.Error("Unhandled error in admin handler", zap.Error(err))
	utils.SendInternalServerError(c, "An error occurred", err)
}

// ListAuditLogs returns paginated audit log entries
func (h *AdminHandler) ListAuditLogs(c *gin.Context) {
	var filter models.AuditLogFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		utils.SendBadRequest(c, "Invalid query parameters", err)
		return
	}
	items, total, err := h.adminService.ListAuditLogs(c.Request.Context(), &filter)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Audit logs retrieved", gin.H{
		"logs":        items,
		"total_count": total,
		"page":        filter.Page,
		"limit":       filter.Limit,
	})
}

// ResolveFeedback marks a feedback item as reviewed or resolved
func (h *AdminHandler) ResolveFeedback(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	feedbackID := c.Param("feedback_id")
	if _, err := uuid.Parse(feedbackID); err != nil {
		utils.SendBadRequest(c, "Invalid feedback ID", err)
		return
	}
	var req models.ResolveFeedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	if err := h.adminService.ResolveFeedback(c.Request.Context(), feedbackID, adminID, req.Status, req.AdminNotes); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Feedback resolved", nil)
}

// CreateAdminInvite generates an invite link for a new admin/moderator
func (h *AdminHandler) CreateAdminInvite(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	var req models.CreateAdminInviteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	invite, err := h.adminService.CreateAdminInvite(c.Request.Context(), &req, adminID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusCreated, "Invite created", invite)
}

// ListAdminInvites returns all pending admin invitations
func (h *AdminHandler) ListAdminInvites(c *gin.Context) {
	items, err := h.adminService.ListAdminInvites(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Invites retrieved", items)
}

// RevokeAdminInvite deletes an unused invite
func (h *AdminHandler) RevokeAdminInvite(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	inviteID := c.Param("invite_id")
	if err := h.adminService.RevokeAdminInvite(c.Request.Context(), inviteID, adminID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Invite revoked", nil)
}

// ListAdmins returns all admin and moderator accounts
func (h *AdminHandler) ListAdmins(c *gin.Context) {
	items, err := h.adminService.ListAdmins(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Admins retrieved", items)
}

// CreateIPBan bans an IP address
func (h *AdminHandler) CreateIPBan(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	var req models.CreateIPBanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	if err := h.adminService.CreateIPBan(c.Request.Context(), &req, adminID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusCreated, "IP banned", nil)
}

// ListIPBans returns all IP bans
func (h *AdminHandler) ListIPBans(c *gin.Context) {
	page := 1
	limit := 50
	if v, err := strconv.Atoi(c.Query("page")); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(c.Query("limit")); err == nil && v > 0 {
		limit = v
	}
	items, total, err := h.adminService.ListIPBans(c.Request.Context(), page, limit)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "IP bans retrieved", gin.H{"bans": items, "total_count": total})
}

// DeleteIPBan removes an IP ban
func (h *AdminHandler) DeleteIPBan(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	banID := c.Param("ban_id")
	if err := h.adminService.DeleteIPBan(c.Request.Context(), banID, adminID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "IP ban removed", nil)
}

// CreateDeviceBan bans a device
func (h *AdminHandler) CreateDeviceBan(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	var req models.CreateDeviceBanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	if err := h.adminService.CreateDeviceBan(c.Request.Context(), &req, adminID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusCreated, "Device banned", nil)
}

// ListDeviceBans returns all device bans
func (h *AdminHandler) ListDeviceBans(c *gin.Context) {
	page := 1
	limit := 50
	if v, err := strconv.Atoi(c.Query("page")); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(c.Query("limit")); err == nil && v > 0 {
		limit = v
	}
	items, total, err := h.adminService.ListDeviceBans(c.Request.Context(), page, limit)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Device bans retrieved", gin.H{"bans": items, "total_count": total})
}

// DeleteDeviceBan removes a device ban
func (h *AdminHandler) DeleteDeviceBan(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	banID := c.Param("ban_id")
	if err := h.adminService.DeleteDeviceBan(c.Request.Context(), banID, adminID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Device ban removed", nil)
}

// BulkDeletePosts soft-deletes multiple posts in one request. Used by the
// admin posts list bulk-action toolbar.
func (h *AdminHandler) BulkDeletePosts(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	if len(req.IDs) == 0 {
		utils.SendBadRequest(c, "ids is required", nil)
		return
	}
	if len(req.IDs) > 200 {
		utils.SendBadRequest(c, "Too many ids (max 200 per request)", nil)
		return
	}
	deleted, failed := 0, 0
	for _, id := range req.IDs {
		if _, err := uuid.Parse(id); err != nil {
			failed++
			continue
		}
		if err := h.adminService.DeletePost(c.Request.Context(), id, adminID); err != nil {
			failed++
			h.logger.Warn("Bulk delete post failed", zap.String("post_id", id), zap.Error(err))
			continue
		}
		deleted++
	}
	utils.SendSuccess(c, http.StatusOK, "Bulk delete complete", gin.H{
		"deleted": deleted,
		"failed":  failed,
	})
}

// BulkDeleteComments soft-deletes multiple comments in one request.
func (h *AdminHandler) BulkDeleteComments(c *gin.Context) {
	adminID, _ := middleware.GetUserID(c)
	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendBadRequest(c, "Invalid request body", err)
		return
	}
	if len(req.IDs) == 0 {
		utils.SendBadRequest(c, "ids is required", nil)
		return
	}
	if len(req.IDs) > 200 {
		utils.SendBadRequest(c, "Too many ids (max 200 per request)", nil)
		return
	}
	deleted, failed := 0, 0
	for _, id := range req.IDs {
		if _, err := uuid.Parse(id); err != nil {
			failed++
			continue
		}
		if err := h.adminService.DeleteComment(c.Request.Context(), id, adminID); err != nil {
			failed++
			h.logger.Warn("Bulk delete comment failed", zap.String("comment_id", id), zap.Error(err))
			continue
		}
		deleted++
	}
	utils.SendSuccess(c, http.StatusOK, "Bulk delete complete", gin.H{
		"deleted": deleted,
		"failed":  failed,
	})
}

// GetInboxCounts returns pending counts for the admin notification bell.
func (h *AdminHandler) GetInboxCounts(c *gin.Context) {
	counts, err := h.adminService.GetInboxCounts(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Inbox counts retrieved", counts)
}

// ListBroadcastHistory returns past admin broadcast notifications grouped by
// (title, message, sent_at minute). Each row shows recipient count.
func (h *AdminHandler) ListBroadcastHistory(c *gin.Context) {
	limit := 50
	if v, err := strconv.Atoi(c.Query("limit")); err == nil && v > 0 && v <= 200 {
		limit = v
	}
	items, err := h.adminService.ListBroadcastHistory(c.Request.Context(), limit)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Broadcast history retrieved", gin.H{
		"items": items,
	})
}
