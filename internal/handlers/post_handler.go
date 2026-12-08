package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/services"
	"github.com/hamsaya/backend/internal/utils"
	"go.uber.org/zap"
)

// parseFloat64 extracts float64 from JSON-decoded interface{} (number types).
func parseFloat64(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}

// PostHandler handles post-related endpoints
type PostHandler struct {
	postService    *services.PostService
	storageService *services.StorageService
	validator      *utils.Validator
	logger         *zap.Logger
}

// NewPostHandler creates a new post handler
func NewPostHandler(
	postService *services.PostService,
	storageService *services.StorageService,
	validator *utils.Validator,
	logger *zap.Logger,
) *PostHandler {
	return &PostHandler{
		postService:    postService,
		storageService: storageService,
		validator:      validator,
		logger:         logger,
	}
}

// CreatePost godoc
// @Summary Create a post
// @Description Create a new post (FEED, EVENT, SELL, or PULL)
// @Tags posts
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body models.CreatePostRequest true "Post creation request"
// @Success 201 {object} utils.Response{data=models.PostResponse}
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /posts [post]
func (h *PostHandler) CreatePost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Read body once so we can fallback-parse location if binding misses it
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", err)
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))

	// Parse request
	var req models.CreatePostRequest
	if err := json.Unmarshal(body, &req); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", err)
		return
	}

	// Fallback: some clients/encoding can leave latitude/longitude unset when using map[string]interface{} or number types
	if req.Latitude == nil || req.Longitude == nil {
		var raw map[string]interface{}
		if json.Unmarshal(body, &raw) == nil {
			if v, ok := raw["latitude"]; ok && v != nil {
				if f, ok := parseFloat64(v); ok {
					req.Latitude = &f
				}
			}
			if v, ok := raw["longitude"]; ok && v != nil {
				if f, ok := parseFloat64(v); ok {
					req.Longitude = &f
				}
			}
			if v, ok := raw["is_location"]; ok && v != nil {
				if b, ok := v.(bool); ok {
					req.IsLocation = &b
				}
			}
			if loc, ok := raw["location"].(map[string]interface{}); ok {
				if req.Location == nil {
					req.Location = &models.CreatePostLocation{}
				}
				if v, ok := loc["latitude"]; ok && v != nil {
					if f, ok := parseFloat64(v); ok {
						req.Location.Latitude = &f
					}
				}
				if v, ok := loc["longitude"]; ok && v != nil {
					if f, ok := parseFloat64(v); ok {
						req.Location.Longitude = &f
					}
				}
			}
		}
	}

	// Validate request
	if err := h.validator.Validate(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, err.Error(), utils.ErrValidation)
		return
	}

	// Create post
	post, err := h.postService.CreatePost(c.Request.Context(), userID.(string), &req)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusCreated, "Post created successfully", post)
}

// GetPost godoc
// @Summary Get a post
// @Description Get a post by ID
// @Tags posts
// @Produce json
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response{data=models.PostResponse}
// @Failure 404 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /posts/{post_id} [get]
func (h *PostHandler) GetPost(c *gin.Context) {
	postID := c.Param("post_id")

	// Get viewer ID (may be nil for unauthenticated requests)
	var viewerID *string
	if id, exists := c.Get("user_id"); exists {
		idStr := id.(string)
		viewerID = &idStr
	}

	// Get post
	post, err := h.postService.GetPost(c.Request.Context(), postID, viewerID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post retrieved successfully", post)
}

// GetPostByPublicSlug returns a post using its readable URL slug.
func (h *PostHandler) GetPostByPublicSlug(c *gin.Context) {
	var viewerID *string
	if id, exists := c.Get("user_id"); exists {
		idStr := id.(string)
		viewerID = &idStr
	}
	post, err := h.postService.GetPostByPublicSlug(c.Request.Context(), c.Param("slug"), viewerID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post retrieved successfully", post)
}

// UpdatePost godoc
// @Summary Update a post
// @Description Update a post
// @Tags posts
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Param request body models.UpdatePostRequest true "Post update request"
// @Success 200 {object} utils.Response{data=models.PostResponse}
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /posts/{post_id} [put]
func (h *PostHandler) UpdatePost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Read body once so we can restore for binding and fallback parse poll_options
	bodyBytes, errRead := io.ReadAll(c.Request.Body)
	if errRead != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", utils.ErrInvalidJSON)
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	var req models.UpdatePostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", utils.ErrInvalidJSON)
		return
	}
	// Fallback: if binding left poll_options empty but body has them, parse manually
	if len(req.PollOptions) == 0 {
		var aux struct {
			PollOptions []string `json:"poll_options"`
		}
		if _ = json.Unmarshal(bodyBytes, &aux); len(aux.PollOptions) >= 2 {
			req.PollOptions = aux.PollOptions
			h.logger.Info("UpdatePost: poll_options restored from body",
				zap.String("post_id", postID),
				zap.Int("count", len(req.PollOptions)),
				zap.Strings("options", req.PollOptions),
			)
		}
	}
	// Fallback: ensure "free" is set from body (in case binding missed it)
	if req.Free == nil {
		var aux struct {
			Free *bool `json:"free"`
		}
		if _ = json.Unmarshal(bodyBytes, &aux); aux.Free != nil {
			req.Free = aux.Free
		}
	}
	logFields := []zap.Field{zap.String("post_id", postID), zap.Int("poll_options_count", len(req.PollOptions)), zap.Strings("poll_options", req.PollOptions)}
	if req.Free != nil {
		logFields = append(logFields, zap.Bool("free", *req.Free))
	}
	h.logger.Info("UpdatePost request", logFields...)

	// Validate request
	if err := h.validator.Validate(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, err.Error(), utils.ErrValidation)
		return
	}

	// Update post
	post, err := h.postService.UpdatePost(c.Request.Context(), postID, userID.(string), &req)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post updated successfully", post)
}

// DeletePost godoc
// @Summary Delete a post
// @Description Delete a post (soft delete)
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /posts/{post_id} [delete]
func (h *PostHandler) DeletePost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Delete post
	if err := h.postService.DeletePost(c.Request.Context(), postID, userID.(string)); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post deleted successfully", nil)
}

// ResellPost godoc
// @Summary Resell an expired sell post
// @Description Reactivates an expired sell post, resets its expiry to 30 days from now
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 403 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /posts/{post_id}/resell [post]
func (h *PostHandler) ResellPost(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	post, err := h.postService.ResellPost(c.Request.Context(), postID, userID.(string))
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post relisted successfully", post)
}

// LikePost godoc
// @Summary Like a post
// @Description Like a post
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /posts/{post_id}/like [post]
func (h *PostHandler) LikePost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Like post
	if err := h.postService.LikePost(c.Request.Context(), userID.(string), postID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post liked successfully", nil)
}

// GetPostLikes godoc
// @Summary List users who liked a post
// @Description Paginated list of the users who liked a post (newest first)
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Param limit query int false "Page size (default 20, max 50)"
// @Param offset query int false "Offset (default 0)"
// @Success 200 {object} utils.Response
// @Router /posts/{post_id}/likes [get]
func (h *PostHandler) GetPostLikes(c *gin.Context) {
	postID := c.Param("post_id")
	viewerID := ""
	if v, ok := c.Get("user_id"); ok {
		viewerID, _ = v.(string)
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	likers, err := h.postService.GetPostLikers(c.Request.Context(), postID, viewerID, limit, offset)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Post likes", likers)
}

// RecordPostView godoc
// @Summary Record a post view
// @Description Records that the authenticated user viewed the post (unique per user)
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Router /posts/{post_id}/view [post]
func (h *PostHandler) RecordPostView(c *gin.Context) {
	viewerID := ""
	if v, ok := c.Get("user_id"); ok {
		viewerID, _ = v.(string)
	}
	postID := c.Param("post_id")
	if err := h.postService.RecordPostView(c.Request.Context(), postID, viewerID); err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "View recorded", nil)
}

// UnlikePost godoc
// @Summary Unlike a post
// @Description Remove like from a post
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Router /posts/{post_id}/like [delete]
func (h *PostHandler) UnlikePost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Unlike post
	if err := h.postService.UnlikePost(c.Request.Context(), userID.(string), postID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post unliked successfully", nil)
}

// BookmarkPost godoc
// @Summary Bookmark a post
// @Description Bookmark a post
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /posts/{post_id}/bookmark [post]
func (h *PostHandler) BookmarkPost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Bookmark post
	if err := h.postService.BookmarkPost(c.Request.Context(), userID.(string), postID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post bookmarked successfully", nil)
}

// UnbookmarkPost godoc
// @Summary Remove bookmark from a post
// @Description Remove bookmark from a post
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Success 200 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Router /posts/{post_id}/bookmark [delete]
func (h *PostHandler) UnbookmarkPost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Unbookmark post
	if err := h.postService.UnbookmarkPost(c.Request.Context(), userID.(string), postID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post unbookmarked successfully", nil)
}

// SharePost godoc
// @Summary Share a post
// @Description Share a post with optional text
// @Tags posts
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param post_id path string true "Post ID"
// @Param share_text body string false "Share text"
// @Success 200 {object} utils.Response{data=models.PostResponse}
// @Failure 401 {object} utils.Response
// @Failure 404 {object} utils.Response
// @Router /posts/{post_id}/share [post]
func (h *PostHandler) SharePost(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	postID := c.Param("post_id")

	// Parse optional share text with validation
	var req struct {
		ShareText *string `json:"share_text,omitempty" validate:"omitempty,max=500"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		// Ignore JSON parsing errors for optional body (e.g., empty body is valid)
		req.ShareText = nil
	}

	// Validate share text length if provided
	if req.ShareText != nil {
		if err := h.validator.Validate(&req); err != nil {
			utils.SendError(c, http.StatusBadRequest, "Share text validation failed", utils.ErrValidation)
			return
		}
	}

	// Share post
	post, err := h.postService.SharePost(c.Request.Context(), userID.(string), postID, req.ShareText)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Post shared successfully", post)
}

// GetFeed godoc
// @Summary Get feed
// @Description Get posts feed with filters
// @Tags posts
// @Produce json
// @Param type query string false "Post type (FEED, EVENT, SELL, PULL)"
// @Param user_id query string false "Filter by user ID"
// @Param category_id query string false "Filter by category ID (for SELL posts)"
// @Param province query string false "Filter by province"
// @Param sort_by query string false "Sort by (recent, trending, nearby)" default(recent)
// @Param limit query int false "Limit" default(20)
// @Param offset query int false "Offset" default(0)
// @Success 200 {object} utils.Response{data=[]models.PostResponse}
// @Failure 500 {object} utils.Response
// @Router /posts [get]
func (h *PostHandler) GetFeed(c *gin.Context) {
	// Get viewer ID (may be nil for unauthenticated requests)
	var viewerID *string
	if id, exists := c.Get("user_id"); exists {
		idStr := id.(string)
		viewerID = &idStr
	}

	// Parse query parameters
	filter := &models.FeedFilter{
		SortBy: "recent",
		Limit:  20,
		Offset: 0,
	}

	if postType := c.Query("type"); postType != "" {
		pt := models.PostType(postType)
		filter.Type = &pt
	}

	if userID := c.Query("user_id"); userID != "" {
		filter.UserID = &userID
	}

	if categoryID := c.Query("category_id"); categoryID != "" {
		filter.CategoryID = &categoryID
	}

	if businessID := c.Query("business_id"); businessID != "" {
		filter.BusinessID = &businessID
	}

	if c.Query("only_business") == "true" {
		filter.OnlyBusiness = true
	}

	if province := c.Query("province"); province != "" {
		filter.Province = &province
	}

	if sortBy := c.Query("sort_by"); sortBy != "" {
		filter.SortBy = sortBy
	}

	if isFree := c.Query("is_free"); isFree == "true" {
		t := true
		filter.IsFree = &t
	}

	if hasDiscount := c.Query("has_discount"); hasDiscount == "true" {
		t := true
		filter.HasDiscount = &t
	}

	if search := c.Query("search"); search != "" {
		filter.Search = &search
	}

	// Location-based filtering
	if latStr := c.Query("latitude"); latStr != "" {
		if lat, err := strconv.ParseFloat(latStr, 64); err == nil {
			filter.Latitude = &lat
		}
	}
	if lngStr := c.Query("longitude"); lngStr != "" {
		if lng, err := strconv.ParseFloat(lngStr, 64); err == nil {
			filter.Longitude = &lng
		}
	}
	if radiusStr := c.Query("radius_km"); radiusStr != "" {
		if radius, err := strconv.ParseFloat(radiusStr, 64); err == nil {
			filter.RadiusKm = &radius
		}
	}

	if limitStr := c.Query("limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil && limit > 0 && limit <= 100 {
			filter.Limit = limit
		}
	}

	// Support both 'page' and 'offset' parameters
	// 'page' takes precedence if both are provided
	page := 1
	if pageStr := c.Query("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
			filter.Offset = (p - 1) * filter.Limit
		}
	} else if offsetStr := c.Query("offset"); offsetStr != "" {
		if offset, err := strconv.Atoi(offsetStr); err == nil && offset >= 0 {
			filter.Offset = offset
			// Calculate page from offset
			page = (offset / filter.Limit) + 1
		}
	}

	// Cursor-based pagination.
	// - recent/nearby: cursor is a RFC3339Nano timestamp (keyset on created_at)
	// - trending:      cursor is a plain integer string representing the next OFFSET,
	//                  because trending results are sorted by a computed score, not a
	//                  stable column, so timestamp keyset pagination cannot be used.
	if cursorStr := c.Query("cursor"); cursorStr != "" {
		if t, err := time.Parse(time.RFC3339Nano, cursorStr); err == nil {
			filter.Cursor = &t
		} else if t, err := time.Parse(time.RFC3339, cursorStr); err == nil {
			filter.Cursor = &t
		} else if offset, err := strconv.Atoi(cursorStr); err == nil && filter.SortBy == "trending" {
			filter.Offset = offset
			page = (offset/filter.Limit) + 1
		}
	}

	// Home feed suppression: hide SELL posts unless promoted. Explicit
	// SELL queries (e.g. /posts?type=SELL from the marketplace screen)
	// bypass this in the repo layer, so SELL discovery still works. Also
	// skip suppression for profile-scoped queries (a business or user's own
	// posts) so their SELL listings show on their profile.
	filter.HideUnpromotedSell = filter.BusinessID == nil && filter.UserID == nil

	// Get feed
	posts, totalCount, err := h.postService.GetFeed(c.Request.Context(), filter, viewerID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	// Build filters map for response
	filters := make(map[string]interface{})
	if filter.Type != nil {
		filters["type"] = string(*filter.Type)
	}
	if filter.UserID != nil {
		filters["user_id"] = *filter.UserID
	}
	if filter.CategoryID != nil {
		filters["category_id"] = *filter.CategoryID
	}
	if filter.Province != nil {
		filters["province"] = *filter.Province
	}

	// Build sorts map for response
	sorts := map[string]interface{}{
		"sort_by": filter.SortBy,
	}

	// Emit next_cursor for all sort modes.
	// Trending uses an integer offset cursor (score-ranked, no stable keyset column).
	// Recent/nearby use a RFC3339Nano timestamp cursor (keyset on created_at).
	if len(posts) > 0 && len(posts) == filter.Limit {
		if filter.SortBy == "trending" {
			sorts["next_cursor"] = strconv.Itoa(filter.Offset + filter.Limit)
		} else {
			sorts["next_cursor"] = posts[len(posts)-1].CreatedAt.UTC().Format(time.RFC3339Nano)
		}
	}

	utils.SendPaginatedWithFilters(c, posts, page, filter.Limit, totalCount, filters, sorts)
}

// GetMyPosts godoc
// GetPersonalizedFeed godoc
// @Summary Get personalized feed
// @Description Returns a cursor-paginated feed assembled from followed users' posts (hybrid fanout)
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "Cursor from previous response (RFC3339Nano)"
// @Param limit query int false "Number of posts to return" default(20)
// @Success 200 {object} utils.Response{data=[]models.PostResponse}
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /posts/feed [get]
func (h *PostHandler) GetPersonalizedFeed(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	limit := 20
	if l, err := strconv.Atoi(c.Query("limit")); err == nil && l > 0 && l <= 100 {
		limit = l
	}

	filter := &models.FeedFilter{SortBy: "recent", Limit: limit}
	if cursorStr := c.Query("cursor"); cursorStr != "" {
		if t, err := time.Parse(time.RFC3339Nano, cursorStr); err == nil {
			filter.Cursor = &t
		} else if t, err := time.Parse(time.RFC3339, cursorStr); err == nil {
			filter.Cursor = &t
		}
	}

	// Home feed suppression: hide SELL posts unless promoted. The fan-out
	// fallback path in PostService.GetPersonalizedFeed forwards the filter
	// to GetFeed, so this propagates correctly.
	filter.HideUnpromotedSell = true

	posts, nextCursor, err := h.postService.GetPersonalizedFeed(c.Request.Context(), userID.(string), filter)
	if err != nil {
		h.handleError(c, err)
		return
	}

	sorts := map[string]interface{}{"sort_by": "recent"}
	if nextCursor != nil {
		sorts["next_cursor"] = nextCursor.UTC().Format(time.RFC3339Nano)
	}
	utils.SendPaginatedWithFilters(c, posts, 1, limit, 0, nil, sorts)
}

// @Summary Get authenticated user's posts
// @Description Get all posts created by the authenticated user
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param limit query int false "Limit" default(20)
// @Param offset query int false "Offset" default(0)
// @Param type query string false "Post type (e.g. SELL)"
// @Param sold query bool false "Sold status"
// @Param expired query bool false "SELL only: true = expired listings, false = still live"
// @Success 200 {object} utils.Response{data=[]models.PostResponse}
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /users/me/posts [get]
func (h *PostHandler) GetMyPosts(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Convert to string
	userIDStr := userID.(string)

	// Parse pagination
	limit := 20
	offset := 0
	page := 1

	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 100 {
			limit = l
		}
	}

	// Support both 'page' and 'offset' parameters
	if pageStr := c.Query("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
			offset = (p - 1) * limit
		}
	} else if offsetStr := c.Query("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil && o >= 0 {
			offset = o
			page = (offset / limit) + 1
		}
	}

	// Get user's posts using feed filter
	filter := &models.FeedFilter{
		UserID: &userIDStr,
		SortBy: "recent",
		Limit:  limit,
		Offset: offset,
	}

	// Filter by post type (e.g., SELL, EVENT, PULL)
	if typeStr := c.Query("type"); typeStr != "" {
		pt := models.PostType(typeStr)
		filter.Type = &pt
	}

	// Filter by sold status (true/false)
	if soldStr := c.Query("sold"); soldStr != "" {
		if s, err := strconv.ParseBool(soldStr); err == nil {
			filter.Sold = &s
		}
	}

	// Filter by expiry window (true = expired only, false = still live). Lets
	// the owner's Selling / Expired tabs paginate server-side.
	if expiredStr := c.Query("expired"); expiredStr != "" {
		if e, err := strconv.ParseBool(expiredStr); err == nil {
			filter.Expired = &e
		}
	}

	// For own SELL posts, include inactive/expired so the Expired tab works.
	if filter.Type != nil && *filter.Type == models.PostTypeSell {
		filter.IncludeInactive = true
	}

	posts, totalCount, err := h.postService.GetFeed(c.Request.Context(), filter, &userIDStr)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendPaginated(c, posts, page, limit, totalCount)
}

// GetMyBookmarks godoc
// @Summary Get bookmarked posts
// @Description Get all bookmarked posts for the authenticated user
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param limit query int false "Limit" default(20)
// @Param offset query int false "Offset" default(0)
// @Success 200 {object} utils.Response{data=[]models.PostResponse}
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /users/me/bookmarks [get]
func (h *PostHandler) GetMyBookmarks(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Parse pagination
	limit := 20
	offset := 0
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 100 {
			limit = l
		}
	}
	if offsetStr := c.Query("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil && o >= 0 {
			offset = o
		}
	}

	// Get bookmarks
	posts, err := h.postService.GetUserBookmarks(c.Request.Context(), userID.(string), limit, offset)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Bookmarks retrieved successfully", posts)
}

// GetMyEvents godoc
// @Summary Get events the user is going to or interested in
// @Description Get EVENT posts where the authenticated user has set interest (going or interested)
// @Tags posts
// @Produce json
// @Security BearerAuth
// @Param event_state query string true "Event state: going or interested"
// @Param page query int false "Page" default(1)
// @Param limit query int false "Limit" default(20)
// @Success 200 {object} utils.Response{data=[]models.PostResponse}
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /users/me/events [get]
func (h *PostHandler) GetMyEvents(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	eventStateStr := c.Query("event_state")
	if eventStateStr == "" {
		utils.SendError(c, http.StatusBadRequest, "event_state is required (going or interested)", utils.ErrValidation)
		return
	}
	var eventState models.EventInterestState
	switch eventStateStr {
	case "going":
		eventState = models.EventInterestGoing
	case "interested":
		eventState = models.EventInterestInterested
	default:
		utils.SendError(c, http.StatusBadRequest, "event_state must be going or interested", utils.ErrValidation)
		return
	}

	limit := 20
	offset := 0
	page := 1
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 100 {
			limit = l
		}
	}
	if pageStr := c.Query("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p >= 0 {
			if p == 0 {
				page, offset = 1, 0
			} else {
				page = p
				offset = (p - 1) * limit
			}
		}
	} else if offsetStr := c.Query("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil && o >= 0 {
			offset = o
			page = (offset / limit) + 1
		}
	}
	_ = page // reserved for future pagination metadata

	posts, err := h.postService.GetUserEventPosts(c.Request.Context(), userID.(string), eventState, limit, offset)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Events retrieved successfully", posts)
}

// UploadPostImage godoc
// @Summary Upload a post image
// @Description Upload an image for a post before creating the post
// @Tags posts
// @Accept multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param file formData file true "Image file to upload"
// @Success 200 {object} utils.Response{data=models.UploadImageResponse}
// @Failure 400 {object} utils.Response
// @Failure 401 {object} utils.Response
// @Failure 500 {object} utils.Response
// @Router /posts/upload-image [post]
func (h *PostHandler) UploadPostImage(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Get file from request
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		utils.SendError(c, http.StatusBadRequest, "No file uploaded", err)
		return
	}
	defer func() { _ = file.Close() }()

	// Per-file size cap. Branch on declared content type — videos get the
	// larger cap, images stay tight to avoid burning CPU on WebP re-encode.
	contentType := header.Header.Get("Content-Type")
	maxBytes := int64(utils.MaxImageUploadBytes)
	if strings.HasPrefix(strings.ToLower(contentType), "video/") {
		maxBytes = utils.MaxVideoUploadBytes
	}
	if !utils.EnforceUploadSize(c, header.Size, maxBytes) {
		return
	}

	// Upload image or video to storage (images 10MB, videos 50MB)
	photo, err := h.storageService.UploadPostAttachment(c.Request.Context(), file, header)
	if err != nil {
		h.handleError(c, err)
		return
	}

	h.logger.Info("Post attachment uploaded successfully",
		zap.String("user_id", userID.(string)),
		zap.String("url", photo.URL),
	)

	utils.SendSuccess(c, http.StatusOK, "Image uploaded successfully", &models.UploadImageResponse{
		Photo: photo,
	})
}

// handleError handles service errors and sends appropriate HTTP responses
func (h *PostHandler) handleError(c *gin.Context, err error) {
	// Check if it's an AppError
	if appErr, ok := err.(*utils.AppError); ok {
		utils.SendError(c, appErr.Code, appErr.Message, appErr.Err)
		return
	}

	// Default to internal server error
	h.logger.Error("Unhandled error in post handler", zap.Error(err))
	utils.SendError(c, http.StatusInternalServerError, "An error occurred", err)
}
