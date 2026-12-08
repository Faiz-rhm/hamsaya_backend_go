package services

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/repositories"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/bgtasks"
	"github.com/hamsaya/backend/pkg/geocoding"
	"github.com/hamsaya/backend/pkg/observability"
	"github.com/hamsaya/backend/pkg/storage"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
)

// enforceBusinessUpdates gates the "only businesses can post FEED/EVENT/PULL"
// rule. Default false so existing/old-app users are unaffected on deploy; set
// env ENFORCE_BUSINESS_UPDATES=true once the business-updates app version is
// live.
var enforceBusinessUpdates = strings.EqualFold(
	strings.TrimSpace(os.Getenv("ENFORCE_BUSINESS_UPDATES")), "true")

// PostService handles post operations
type PostService struct {
	postRepo            repositories.PostRepository
	pollRepo            repositories.PollRepository
	userRepo            repositories.UserRepository
	businessRepo        repositories.BusinessRepository
	relationshipsRepo   repositories.RelationshipsRepository
	categoryRepo        repositories.CategoryRepository
	eventRepo           repositories.EventRepository
	notificationService *NotificationService
	fanoutService       *FanoutService
	fanoutRepo          repositories.FanoutRepository
	dailyLimitService   *DailyLimitService
	automodService      *AutomodService
	storageBucketName   string
	logger              *zap.Logger
}

// NewPostService creates a new post service
func NewPostService(
	postRepo repositories.PostRepository,
	pollRepo repositories.PollRepository,
	userRepo repositories.UserRepository,
	businessRepo repositories.BusinessRepository,
	relationshipsRepo repositories.RelationshipsRepository,
	categoryRepo repositories.CategoryRepository,
	eventRepo repositories.EventRepository,
	notificationService *NotificationService,
	fanoutService *FanoutService,
	fanoutRepo repositories.FanoutRepository,
	dailyLimitService *DailyLimitService,
	automodService *AutomodService,
	storageBucketName string,
	logger *zap.Logger,
) *PostService {
	return &PostService{
		postRepo:            postRepo,
		pollRepo:            pollRepo,
		userRepo:            userRepo,
		businessRepo:        businessRepo,
		relationshipsRepo:   relationshipsRepo,
		categoryRepo:        categoryRepo,
		eventRepo:           eventRepo,
		notificationService: notificationService,
		fanoutService:       fanoutService,
		fanoutRepo:          fanoutRepo,
		dailyLimitService:   dailyLimitService,
		automodService:      automodService,
		storageBucketName:   storageBucketName,
		logger:              logger,
	}
}

// GetDailyLimitService exposes the limit service so the handler can render
// a 429 with the proper payload + power the GET /posts/daily-limits endpoint.
func (s *PostService) GetDailyLimitService() *DailyLimitService {
	return s.dailyLimitService
}

// matchUserMessage builds a user-visible explanation of an automod
// match. Description (admin-supplied) wins because it's tuned;
// otherwise we fall back to the matched pattern.
func matchUserMessage(m AutomodMatch) string {
	if m.Description != "" {
		return m.Description
	}
	return "matched a content rule"
}

// defaultAvatarColorForBusiness returns a deterministic hex color for business ID when DB has no avatar_color.
var postDefaultBusinessAvatarColors = []string{
	"#7C6274", "#6B8E9F", "#8B9A6B", "#9B7B8E", "#6A8B7C", "#8B756B", "#7B8B9E", "#9A7B6C",
}

func defaultAvatarColorForBusinessID(businessID string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(businessID)) // fnv.Hash.Write is documented never to error
	return postDefaultBusinessAvatarColors[int(h.Sum32())%len(postDefaultBusinessAvatarColors)]
}

func hasPostAddress(parts ...*string) bool {
	for _, part := range parts {
		if part != nil && strings.TrimSpace(*part) != "" {
			return true
		}
	}
	return false
}

func (s *PostService) fillPostAddressFromCoordinates(ctx context.Context, post *models.Post) {
	if hasPostAddress(post.Province, post.District, post.Neighborhood) {
		return
	}
	latitude, longitude := post.AddressLocation.P.Y, post.AddressLocation.P.X
	if post.Type == models.PostTypeSell {
		// Match the rounded center used by the public listing map.
		latitude = math.Round(latitude*100) / 100
		longitude = math.Round(longitude*100) / 100
	}
	address, err := geocoding.ReverseGeocode(ctx, latitude, longitude)
	if err != nil {
		s.logger.Warn("Reverse geocode failed for post location",
			zap.Float64("lat", latitude), zap.Float64("lng", longitude), zap.Error(err))
		return
	}
	if address == nil {
		return
	}
	if !hasPostAddress(post.Country) {
		post.Country = stringPtr(address.Country)
	}
	post.Province = stringPtr(address.Province)
	post.District = stringPtr(address.District)
	post.Neighborhood = stringPtr(address.Neighborhood)
}

// CreatePost creates a new post
func (s *PostService) CreatePost(ctx context.Context, userID string, req *models.CreatePostRequest) (*models.PostResponse, error) {
	// Validate post type specific requirements
	if err := s.validatePostRequest(req); err != nil {
		return nil, err
	}

	// Idempotency: the mobile durable upload queue retries a post job until it
	// records success. A create that succeeded but whose ack was lost (app
	// killed before the client removed the job) would otherwise be replayed
	// into a duplicate. If the same (user, client_token) already produced a
	// post, return it instead of creating another — no daily-limit consumed.
	if req.ClientToken != nil && *req.ClientToken != "" {
		if existing, lookupErr := s.postRepo.GetByClientToken(ctx, userID, *req.ClientToken); lookupErr == nil && existing != nil {
			s.logger.Info("CreatePost idempotent hit; returning existing post",
				zap.String("user_id", userID), zap.String("post_id", existing.ID))
			return s.GetPost(ctx, existing.ID, &userID)
		}
	}

	// Product rule (opt-in): normal users only create marketplace (SELL)
	// listings; FEED/EVENT/PULL are business updates requiring business_id.
	// OFF by default so existing users on OLD app versions keep posting as
	// before — flip ENFORCE_BUSINESS_UPDATES=true only after the new app is
	// rolled out. Admins always bypass.
	if enforceBusinessUpdates && req.Type != models.PostTypeSell &&
		(req.BusinessID == nil || *req.BusinessID == "") {
		if user, uerr := s.userRepo.GetByID(ctx, userID); uerr != nil ||
			user == nil || user.Role != models.RoleAdmin {
			return nil, utils.NewForbiddenError(
				"Only business pages can post updates. Create a business page to post, or use Sell to list an item.",
				nil,
			)
		}
	}

	// Posting on behalf of a business requires owning it — otherwise any
	// caller could publish as any business by passing its id. Admins bypass
	// (admin panel posts on behalf of owners).
	if req.BusinessID != nil && *req.BusinessID != "" {
		business, berr := s.businessRepo.GetByID(ctx, *req.BusinessID)
		if berr != nil {
			return nil, utils.NewNotFoundError("Business not found", berr)
		}
		if business.UserID != userID {
			if user, uerr := s.userRepo.GetByID(ctx, userID); uerr != nil ||
				user == nil || user.Role != models.RoleAdmin {
				return nil, utils.NewForbiddenError("You don't own this business", nil)
			}
		}
	}

	// Automod scan — runs before any DB writes so a 'block' rule rejects
	// the request without bumping daily-limit counters or creating
	// half-baked rows. 'flag' and 'shadow' continue creation; flagging
	// is handled after the post is persisted (we need the post_id).
	var automodMatch AutomodMatch
	if s.automodService != nil {
		var title, desc string
		if req.Title != nil {
			title = *req.Title
		}
		if req.Description != nil {
			desc = *req.Description
		}
		match, err := s.automodService.Scan(ctx, title+"\n"+desc)
		if err != nil {
			s.logger.Warn("automod scan error; allowing post (fail-open)", zap.Error(err))
		} else if match.Action == "block" {
			return nil, utils.NewBadRequestError(
				"Post blocked by automod: "+matchUserMessage(match),
				ErrAutomodBlocked,
			)
		} else {
			automodMatch = match
		}
	}
	_ = automodMatch // referenced after the create completes; keep linter quiet here

	// Daily-limit gate (admin role bypassed inside the service). Counter is
	// pre-incremented; if downstream creation fails we Refund() to restore
	// the slot. Only checked when the limit service is wired (tests using
	// PostService without it skip the gate).
	if s.dailyLimitService != nil {
		user, uerr := s.userRepo.GetByID(ctx, userID)
		role := models.RoleUser
		if uerr == nil && user != nil {
			role = user.Role
		}
		onBusiness := req.BusinessID != nil && *req.BusinessID != ""
		if err := s.dailyLimitService.CheckAndIncrement(
			ctx, userID, role, string(req.Type), onBusiness,
		); err != nil {
			if errors.Is(err, ErrDailyLimitExceeded) {
				return nil, utils.NewTooManyRequestsError(
					"Daily post limit reached for this type. Try again tomorrow.",
					err,
				)
			}
			// Limit subsystem (Redis/DB) is unavailable. Fail closed: a
			// silent fall-through lets users bypass the cap during outages,
			// which is exactly what the user reported (10 posts / day on a
			// 5-cap account). Better to return 503 and let the client
			// retry than to silently lift the cap.
			s.logger.Error("daily limit check error; failing closed", zap.Error(err))
			return nil, utils.NewInternalError("Daily limit service unavailable", err)
		}
	}

	// Create post
	postID := uuid.New().String()
	now := time.Now()

	post := &models.Post{
		ID:          postID,
		UserID:      &userID,
		BusinessID:  req.BusinessID,
		Type:        req.Type,
		Title:       req.Title,
		Description: req.Description,
		Status:      true,
		Visibility:  models.VisibilityPublic,
		CreatedAt:   now,
		UpdatedAt:   now,
		ClientToken: req.ClientToken,
	}

	// Set visibility if provided
	if req.Visibility != "" {
		post.Visibility = req.Visibility
	}

	// Handle sell-specific fields
	if req.Type == models.PostTypeSell {
		post.Currency = req.Currency
		post.Price = req.Price
		post.Discount = req.Discount
		if req.Free != nil {
			post.Free = *req.Free
		}
		post.CategoryID = req.CategoryID
		post.CountryCode = req.CountryCode
		post.ContactNo = req.ContactNo

		// Auto-expire SELL posts after 30 days
		expiry := now.AddDate(0, 1, 0) // 1 month from creation
		post.ExpiredAt = &expiry
	}

	// Handle event-specific fields
	if req.Type == models.PostTypeEvent {
		post.StartDate = req.StartDate
		post.StartTime = req.StartTime
		post.EndDate = req.EndDate
		post.EndTime = req.EndTime
		eventState := models.EventStateUpcoming
		post.EventState = &eventState
	}

	// Handle location (top-level or nested from app) — must run before Create so DB has address_location/is_location
	lat, lon := req.Latitude, req.Longitude
	if (lat == nil || lon == nil) && req.Location != nil {
		lat, lon = req.Location.Latitude, req.Location.Longitude
	}
	if lat != nil && lon != nil {
		post.AddressLocation = &pgtype.Point{
			P:     pgtype.Vec2{X: *lon, Y: *lat},
			Valid: true,
		}
		post.Country = req.Country
		post.Province = req.Province
		post.District = req.District
		post.Neighborhood = req.Neighborhood
		s.fillPostAddressFromCoordinates(ctx, post)
		if req.IsLocation != nil {
			post.IsLocation = *req.IsLocation
		} else {
			post.IsLocation = true
		}
	} else if req.IsLocation != nil {
		post.IsLocation = *req.IsLocation
	}

	// Shared post reference (must be set before Create)
	if req.OriginalPostID != nil {
		post.OriginalPostID = req.OriginalPostID
	}

	// Create post in database first (needed before creating poll)
	if err := s.postRepo.Create(ctx, post); err != nil {
		// Concurrent replay of the same job: another request already inserted
		// this client_token and tripped the partial unique index. Treat as an
		// idempotent hit — return the winning post, refund the slot we took.
		if req.ClientToken != nil && *req.ClientToken != "" {
			if existing, lookupErr := s.postRepo.GetByClientToken(ctx, userID, *req.ClientToken); lookupErr == nil && existing != nil {
				if s.dailyLimitService != nil {
					s.dailyLimitService.Refund(ctx, userID, string(req.Type))
				}
				return s.GetPost(ctx, existing.ID, &userID)
			}
		}
		s.logger.Error("Failed to create post", zap.String("user_id", userID), zap.Error(err))
		// Refund the daily-limit slot we pre-incremented above so the user
		// is not punished for a backend failure outside their control.
		if s.dailyLimitService != nil {
			s.dailyLimitService.Refund(ctx, userID, string(req.Type))
		}
		return nil, utils.NewInternalError("Failed to create post", err)
	}

	// Handle poll creation for PULL posts
	if req.Type == models.PostTypePull {
		// Get poll options from either poll_options or poll.options
		var pollOptions []string
		if len(req.PollOptions) > 0 {
			pollOptions = req.PollOptions
		} else if req.Poll != nil && len(req.Poll.Options) > 0 {
			pollOptions = req.Poll.Options
		}

		if len(pollOptions) > 0 {
			// Create poll
			poll := &models.Poll{
				ID:        uuid.New().String(),
				PostID:    postID,
				CreatedAt: now,
				UpdatedAt: now,
			}

			if err := s.pollRepo.Create(ctx, poll); err != nil {
				s.logger.Error("Failed to create poll",
					zap.String("post_id", postID),
					zap.Error(err),
				)
				// Delete the post since poll creation failed
				_ = s.postRepo.Delete(ctx, postID)
				// Refund the daily-limit slot — the user's quota should not
				// be consumed when the post is rolled back.
				if s.dailyLimitService != nil {
					s.dailyLimitService.Refund(ctx, userID, string(req.Type))
				}
				return nil, utils.NewInternalError("Failed to create poll for post", err)
			}

			// Create poll options
			for _, optionText := range pollOptions {
				option := &models.PollOption{
					ID:        uuid.New().String(),
					PollID:    poll.ID,
					Option:    optionText,
					VoteCount: 0,
					CreatedAt: now,
					UpdatedAt: now,
				}

				if err := s.pollRepo.CreateOption(ctx, option); err != nil {
					s.logger.Error("Failed to create poll option",
						zap.String("poll_id", poll.ID),
						zap.String("option", optionText),
						zap.Error(err),
					)
					// Continue with other options instead of failing completely
				}
			}

			s.logger.Info("Poll created for PULL post",
				zap.String("post_id", postID),
				zap.String("poll_id", poll.ID),
				zap.Int("options_count", len(pollOptions)),
			)
		}
	}

	// Create attachments if provided (full Photo or URL-only).
	// Stagger CreatedAt by index so attachments read back in upload order:
	// reads use ORDER BY created_at ASC, and a shared timestamp would tie and
	// resolve arbitrarily — dropping the user-chosen cover (index 0) from the
	// front, which the SELL card relies on as the cover image.
	if len(req.Attachments) > 0 {
		for i, raw := range req.Attachments {
			photo, err := models.ParseAttachmentPhoto(raw)
			if err != nil {
				s.logger.Warn("Failed to parse attachment", zap.Error(err))
				continue
			}
			if photo.URL == "" {
				continue
			}
			attachAt := now.Add(time.Duration(i) * time.Millisecond)
			attachment := &models.Attachment{
				ID:        uuid.New().String(),
				PostID:    postID,
				Photo:     photo,
				CreatedAt: attachAt,
				UpdatedAt: attachAt,
			}

			if err := s.postRepo.CreateAttachment(ctx, attachment); err != nil {
				s.logger.Error("Failed to create attachment",
					zap.String("post_id", postID),
					zap.Error(err),
				)
			}
		}
	}

	s.logger.Info("Post created",
		zap.String("post_id", postID),
		zap.String("user_id", userID),
		zap.String("type", string(req.Type)),
	)

	observability.RecordPostCreated(ctx, string(req.Type))

	// Notify followers of the new post (user followers or business followers).
	// Dispatched through bgtasks so the work is awaited on graceful shutdown
	// instead of leaking when the request context is cancelled.
	businessID := req.BusinessID
	if post.Visibility != models.VisibilityFriends && post.Visibility != models.VisibilityPrivate {
		bgtasks.Submit(func(taskCtx context.Context) {
			s.notifyFollowersOfNewPost(taskCtx, postID, userID, businessID)
		})
	}

	// Fan out post to followers' feeds (skipped for celebrity authors with >10K followers).
	// SELL posts are explicitly excluded from fan-out: they are commerce, not
	// social content, and live in the dedicated /sales screen + paid promoted
	// slots, not in followers' home feeds.
	if req.Type != models.PostTypeSell {
		bgtasks.Submit(func(taskCtx context.Context) {
			s.fanoutService.FanoutPost(taskCtx, postID, userID)
		})
	}

	// Return enriched post
	return s.GetPost(ctx, postID, &userID)
}

func (s *PostService) canViewAudience(ctx context.Context, post *models.Post, viewerID *string) bool {
	if post.Visibility == "" || post.Visibility == models.VisibilityPublic || post.Visibility == models.VisibilityViewOnly {
		return true
	}
	if viewerID == nil || *viewerID == "" {
		return false
	}
	if post.UserID != nil && *post.UserID == *viewerID {
		return true
	}
	allowed, err := s.postRepo.CanViewAudience(ctx, post.ID, *viewerID)
	return err == nil && allowed
}

// GetPost gets a post by ID with full details
func (s *PostService) GetPost(ctx context.Context, postID string, viewerID *string) (*models.PostResponse, error) {
	// Get post
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		s.logger.Warn("Post not found", zap.String("post_id", postID), zap.Error(err))
		return nil, utils.NewNotFoundError("Post not found", err)
	}

	if !s.canViewAudience(ctx, post, viewerID) {
		return nil, utils.NewNotFoundError("Post not found", nil)
	}
	return s.enrichPost(ctx, post, viewerID)
}

// GetPostByPublicSlug resolves a readable public slug to its post without exposing its UUID in the URL.
func (s *PostService) GetPostByPublicSlug(ctx context.Context, slug string, viewerID *string) (*models.PostResponse, error) {
	parts := strings.Split(slug, "-")
	token := parts[len(parts)-1]
	if len(token) != 16 {
		return nil, utils.NewNotFoundError("Post not found", nil)
	}
	id, err := s.postRepo.GetIDByPublicToken(ctx, token)
	if err != nil {
		return nil, utils.NewNotFoundError("Post not found", err)
	}
	return s.GetPost(ctx, id, viewerID)
}

// GetPostLikers returns the "liked by" payload: total likes, total views, and
// the (paginated) list of likers newest-first.
func (s *PostService) GetPostLikers(ctx context.Context, postID, viewerID string, limit, offset int) (*models.PostLikesResponse, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	likers, err := s.postRepo.GetPostLikers(ctx, postID, viewerID, limit, offset)
	if err != nil {
		s.logger.Error("Failed to get post likers", zap.String("post_id", postID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get likers", err)
	}
	// Totals are best-effort — a count failure shouldn't drop the list.
	totalLikes, _ := s.postRepo.CountPostLikes(ctx, postID)
	totalViews, _ := s.postRepo.CountPostViews(ctx, postID)
	return &models.PostLikesResponse{
		TotalLikes: totalLikes,
		TotalViews: totalViews,
		Users:      likers,
	}, nil
}

// RecordPostView records that viewerID has seen the post (unique per user).
func (s *PostService) RecordPostView(ctx context.Context, postID, viewerID string) error {
	if viewerID == "" {
		return nil
	}
	if err := s.postRepo.RecordPostView(ctx, viewerID, postID); err != nil {
		s.logger.Warn("Failed to record post view", zap.String("post_id", postID), zap.Error(err))
		return utils.NewInternalError("Failed to record view", err)
	}
	return nil
}

// UpdatePost updates a post
func (s *PostService) UpdatePost(ctx context.Context, postID, userID string, req *models.UpdatePostRequest) (*models.PostResponse, error) {
	// Get existing post
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		return nil, utils.NewNotFoundError("Post not found", err)
	}

	// Check ownership
	if post.UserID == nil || *post.UserID != userID {
		return nil, utils.NewForbiddenError("You don't have permission to update this post", nil)
	}
	// VIEW_ONLY visibility is only allowed for FEED posts
	if req.Visibility != nil && *req.Visibility == models.VisibilityViewOnly && post.Type != models.PostTypeFeed {
		return nil, utils.NewBadRequestError("View only visibility is only allowed for feed posts", nil)
	}

	// Capture the pre-update sold flag so we can detect the not-sold → sold
	// transition after the write (bookmarkers get a SELL_SOLD heads-up).
	wasSold := post.Sold

	// Update fields
	if req.Title != nil {
		post.Title = req.Title
	}
	if req.Description != nil {
		post.Description = req.Description
	}
	if req.Visibility != nil {
		post.Visibility = *req.Visibility
	}
	if req.Price != nil {
		post.Price = req.Price
	}
	if req.Discount != nil {
		post.Discount = req.Discount
	}
	if req.Free != nil {
		post.Free = *req.Free
	}
	if req.Sold != nil {
		post.Sold = *req.Sold
	}
	if req.StartDate != nil {
		post.StartDate = req.StartDate
	}
	if req.StartTime != nil {
		post.StartTime = req.StartTime
	}
	if req.EndDate != nil {
		post.EndDate = req.EndDate
	}
	if req.EndTime != nil {
		post.EndTime = req.EndTime
	}
	if req.Currency != nil {
		post.Currency = req.Currency
	}
	if req.ContactNo != nil {
		post.ContactNo = req.ContactNo
	}
	if req.CountryCode != nil {
		post.CountryCode = req.CountryCode
	}
	if req.IsLocation != nil {
		post.IsLocation = *req.IsLocation
	}
	if req.CategoryID != nil {
		post.CategoryID = req.CategoryID
	}

	// Location: same logic as create (top-level or nested)
	lat, lon := req.Latitude, req.Longitude
	if (lat == nil || lon == nil) && req.Location != nil {
		lat, lon = req.Location.Latitude, req.Location.Longitude
	}
	if lat != nil && lon != nil {
		if previous := post.AddressLocation; previous == nil || !previous.Valid || previous.P.X != *lon || previous.P.Y != *lat {
			post.Country, post.Province, post.District, post.Neighborhood = nil, nil, nil, nil
		}
		post.AddressLocation = &pgtype.Point{
			P:     pgtype.Vec2{X: *lon, Y: *lat},
			Valid: true,
		}
		if req.Country != nil {
			post.Country = req.Country
		}
		if req.Province != nil {
			post.Province = req.Province
		}
		if req.District != nil {
			post.District = req.District
		}
		if req.Neighborhood != nil {
			post.Neighborhood = req.Neighborhood
		}
		s.fillPostAddressFromCoordinates(ctx, post)
		if req.IsLocation != nil {
			post.IsLocation = *req.IsLocation
		} else {
			post.IsLocation = true
		}
	}

	post.UpdatedAt = time.Now()

	// Update in database
	if err := s.postRepo.Update(ctx, post); err != nil {
		s.logger.Error("Failed to update post", zap.String("post_id", postID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to update post", err)
	}

	// SELL listing just marked sold — tell everyone who saved it so they stop
	// waiting (best-effort, actor-less system notification).
	if post.Type == models.PostTypeSell && !wasSold && post.Sold && s.notificationService != nil {
		s.notifySellSoldToBookmarkers(post)
	}

	// ── Attachment changes ──────────────────────────────────────────────

	// Remove requested attachments (scoped to this post for safety).
	for _, attID := range req.DeletedAttachments {
		if attID == "" {
			continue
		}
		if err := s.postRepo.DeleteAttachmentForPost(ctx, postID, attID); err != nil {
			s.logger.Warn("Failed to delete attachment on update",
				zap.String("post_id", postID),
				zap.String("attachment_id", attID),
				zap.Error(err),
			)
		}
	}

	// Add new attachments (same parsing as create: accepts Photo objects or bare URL strings).
	// Stagger CreatedAt by index to preserve upload/cover order (see create path).
	if len(req.Attachments) > 0 {
		now := time.Now()
		for i, raw := range req.Attachments {
			photo, err := models.ParseAttachmentPhoto(raw)
			if err != nil {
				s.logger.Warn("Failed to parse attachment on update", zap.Error(err))
				continue
			}
			if photo.URL == "" {
				continue
			}
			attachAt := now.Add(time.Duration(i) * time.Millisecond)
			attachment := &models.Attachment{
				ID:        uuid.New().String(),
				PostID:    postID,
				Photo:     photo,
				CreatedAt: attachAt,
				UpdatedAt: attachAt,
			}
			if err := s.postRepo.CreateAttachment(ctx, attachment); err != nil {
				s.logger.Error("Failed to create attachment on update",
					zap.String("post_id", postID),
					zap.Error(err),
				)
			}
		}
	}

	// ── PULL: update poll options (replace all options when poll_options sent) ──
	isPull := strings.EqualFold(string(post.Type), string(models.PostTypePull))
	if isPull && len(req.PollOptions) >= 2 {
		s.logger.Info("Updating poll options for PULL post",
			zap.String("post_id", postID),
			zap.String("post_type", string(post.Type)),
			zap.Int("poll_options_count", len(req.PollOptions)),
			zap.Strings("poll_options", req.PollOptions),
		)
		poll, err := s.pollRepo.GetByPostID(ctx, postID)
		if err != nil {
			s.logger.Error("Failed to get poll for update", zap.String("post_id", postID), zap.Error(err))
			return nil, utils.NewNotFoundError("Poll not found for this post", err)
		}
		if err := s.pollRepo.DeleteOptionsByPollID(ctx, poll.ID); err != nil {
			s.logger.Error("Failed to delete old poll options", zap.String("poll_id", poll.ID), zap.Error(err))
			return nil, utils.NewInternalError("Failed to update poll options", err)
		}
		now := time.Now()
		for _, optionText := range req.PollOptions {
			option := &models.PollOption{
				ID:        uuid.New().String(),
				PollID:    poll.ID,
				Option:    optionText,
				VoteCount: 0,
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := s.pollRepo.CreateOption(ctx, option); err != nil {
				s.logger.Error("Failed to create poll option on update",
					zap.String("poll_id", poll.ID),
					zap.String("option", optionText),
					zap.Error(err),
				)
				return nil, utils.NewInternalError("Failed to create poll option: "+optionText, err)
			}
		}
		s.logger.Info("Poll options updated", zap.String("post_id", postID), zap.Int("options", len(req.PollOptions)))
	}

	s.logger.Info("Post updated", zap.String("post_id", postID), zap.String("user_id", userID))

	// Return enriched post
	return s.GetPost(ctx, postID, &userID)
}

// DeletePost soft deletes a post
func (s *PostService) DeletePost(ctx context.Context, postID, userID string) error {
	// Get existing post
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		return utils.NewNotFoundError("Post not found", err)
	}

	// Check ownership
	if post.UserID == nil || *post.UserID != userID {
		return utils.NewForbiddenError("You don't have permission to delete this post", nil)
	}

	// Delete post
	if err := s.postRepo.Delete(ctx, postID); err != nil {
		s.logger.Error("Failed to delete post", zap.String("post_id", postID), zap.Error(err))
		return utils.NewInternalError("Failed to delete post", err)
	}

	s.logger.Info("Post deleted", zap.String("post_id", postID), zap.String("user_id", userID))
	return nil
}

// LikePost likes a post
func (s *PostService) LikePost(ctx context.Context, userID, postID string) error {
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		return utils.NewNotFoundError("Post not found", err)
	}

	if err := s.postRepo.LikePost(ctx, userID, postID); err != nil {
		s.logger.Error("Failed to like post", zap.String("post_id", postID), zap.Error(err))
		return utils.NewInternalError("Failed to like post", err)
	}

	s.logger.Info("Post liked", zap.String("post_id", postID), zap.String("user_id", userID))

	if post.UserID != nil && *post.UserID != userID && s.notificationService != nil {
		recipient := *post.UserID
		bgtasks.Submit(func(taskCtx context.Context) {
			s.sendPostNotification(taskCtx, userID, recipient, postID, models.NotificationTypeLike, "liked your post")
		})
	}

	return nil
}

// UnlikePost unlikes a post
func (s *PostService) UnlikePost(ctx context.Context, userID, postID string) error {
	// Unlike post (idempotent)
	if err := s.postRepo.UnlikePost(ctx, userID, postID); err != nil {
		s.logger.Error("Failed to unlike post", zap.String("post_id", postID), zap.Error(err))
		return utils.NewInternalError("Failed to unlike post", err)
	}

	s.logger.Info("Post unliked", zap.String("post_id", postID), zap.String("user_id", userID))
	return nil
}

// BookmarkPost bookmarks a post
func (s *PostService) BookmarkPost(ctx context.Context, userID, postID string) error {
	// Check if post exists
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		return utils.NewNotFoundError("Post not found", err)
	}

	// Bookmark post (idempotent)
	if err := s.postRepo.BookmarkPost(ctx, userID, postID); err != nil {
		s.logger.Error("Failed to bookmark post", zap.String("post_id", postID), zap.Error(err))
		return utils.NewInternalError("Failed to bookmark post", err)
	}

	// A saved SELL listing is a buying signal — let the seller know
	// (best-effort; skip self-saves).
	if post.Type == models.PostTypeSell && post.UserID != nil && *post.UserID != userID &&
		s.notificationService != nil {
		recipient := *post.UserID
		bgtasks.Submit(func(taskCtx context.Context) {
			s.sendPostNotification(taskCtx, userID, recipient, postID,
				models.NotificationTypeSellInterested, "saved your listing")
		})
	}

	s.logger.Info("Post bookmarked", zap.String("post_id", postID), zap.String("user_id", userID))
	return nil
}

// UnbookmarkPost removes a bookmark
func (s *PostService) UnbookmarkPost(ctx context.Context, userID, postID string) error {
	// Unbookmark post (idempotent)
	if err := s.postRepo.UnbookmarkPost(ctx, userID, postID); err != nil {
		s.logger.Error("Failed to unbookmark post", zap.String("post_id", postID), zap.Error(err))
		return utils.NewInternalError("Failed to unbookmark post", err)
	}

	s.logger.Info("Post unbookmarked", zap.String("post_id", postID), zap.String("user_id", userID))
	return nil
}

// SharePost shares a post
func (s *PostService) SharePost(ctx context.Context, userID, originalPostID string, shareText *string) (*models.PostResponse, error) {
	// Check if original post exists
	originalPost, err := s.postRepo.GetByID(ctx, originalPostID)
	if err != nil {
		return nil, utils.NewNotFoundError("Original post not found", err)
	}

	if originalPost.Visibility == models.VisibilityFriends || originalPost.Visibility == models.VisibilityPrivate {
		return nil, utils.NewForbiddenError("Neighborhood posts cannot be reposted", nil)
	}

	// Create share record
	shareID := uuid.New().String()
	share := &models.PostShare{
		ID:             shareID,
		UserID:         userID,
		OriginalPostID: originalPostID,
		ShareText:      shareText,
		CreatedAt:      time.Now(),
	}

	// Always create a new post for the repost so it appears in the feed.
	// Whatever the original type (FEED, PULL, EVENT, SELL), the repost is always a FEED post.
	desc := "Shared a post"
	if shareText != nil && *shareText != "" {
		desc = *shareText
	}
	sharePostReq := &models.CreatePostRequest{
		Type:           models.PostTypeFeed,
		Description:    &desc,
		OriginalPostID: &originalPostID,
	}

	sharePost, err := s.CreatePost(ctx, userID, sharePostReq)
	if err != nil {
		return nil, err
	}

	share.SharedPostID = &sharePost.ID

	// Save share record
	if err := s.postRepo.SharePost(ctx, share); err != nil {
		s.logger.Error("Failed to share post", zap.String("post_id", originalPostID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to share post", err)
	}

	s.logger.Info("Post shared",
		zap.String("original_post_id", originalPostID),
		zap.String("user_id", userID),
	)

	if originalPost.UserID != nil && *originalPost.UserID != userID && s.notificationService != nil {
		recipient := *originalPost.UserID
		bgtasks.Submit(func(taskCtx context.Context) {
			s.sendPostNotification(taskCtx, userID, recipient, originalPostID, models.NotificationTypePostShare, "shared your post")
		})
	}

	// Return the original post or the new shared post
	if share.SharedPostID != nil {
		return s.GetPost(ctx, *share.SharedPostID, &userID)
	}

	return s.GetPost(ctx, originalPostID, &userID)
}

// GetFeed gets posts for the feed
func (s *PostService) GetFeed(ctx context.Context, filter *models.FeedFilter, viewerID *string) ([]*models.PostResponse, int64, error) {
	// Propagate viewer to repo so the SQL excludes posts by users this viewer
	// has blocked (and posts by users who blocked this viewer).
	if viewerID != nil && *viewerID != "" && filter.ViewerID == "" {
		filter.ViewerID = *viewerID
	}

	// Get total count for pagination
	totalCount, err := s.postRepo.CountFeed(ctx, filter)
	if err != nil {
		s.logger.Error("Failed to count feed", zap.Error(err))
		return nil, 0, utils.NewInternalError("Failed to count feed", err)
	}

	// Get posts from repository
	posts, err := s.postRepo.GetFeed(ctx, filter)
	if err != nil {
		s.logger.Error("Failed to get feed", zap.Error(err))
		return nil, 0, utils.NewInternalError("Failed to get feed", err)
	}

	enrichedPosts := s.enrichPostsBatch(ctx, posts, viewerID)

	return enrichedPosts, totalCount, nil
}

// GetUserBookmarks gets bookmarked posts for a user
func (s *PostService) GetUserBookmarks(ctx context.Context, userID string, limit, offset int) ([]*models.PostResponse, error) {
	posts, err := s.postRepo.GetUserBookmarks(ctx, userID, limit, offset)
	if err != nil {
		s.logger.Error("Failed to get bookmarks", zap.String("user_id", userID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get bookmarks", err)
	}

	return s.enrichPostsBatch(ctx, posts, &userID), nil
}

// GetUserEventPosts gets EVENT posts that the user is going to or interested in
func (s *PostService) GetUserEventPosts(ctx context.Context, userID string, eventState models.EventInterestState, limit, offset int) ([]*models.PostResponse, error) {
	posts, err := s.postRepo.GetUserEventPosts(ctx, userID, eventState, limit, offset)
	if err != nil {
		s.logger.Error("Failed to get user event posts", zap.String("user_id", userID), zap.String("event_state", string(eventState)), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get event posts", err)
	}

	return s.enrichPostsBatch(ctx, posts, &userID), nil
}

// GetPersonalizedFeed returns a cursor-paginated feed for viewerID assembled from
// two sources merged together:
//   - user_feeds rows (posts fanned out from non-celebrity authors)
//   - posts from celebrity authors (queried on read to avoid write-amplification)
func (s *PostService) GetPersonalizedFeed(ctx context.Context, viewerID string, filter *models.FeedFilter) ([]*models.PostResponse, *time.Time, error) {
	fanoutIDs, lastCursor, err := s.fanoutRepo.GetPersonalizedFeed(ctx, viewerID, filter.Cursor, filter.Limit)
	if err != nil {
		return nil, nil, utils.NewInternalError("Failed to get personalized feed", err)
	}

	celebIDs, _ := s.fanoutRepo.GetCelebrityPostIDs(ctx, viewerID, filter.Cursor, filter.Limit)

	allIDs := mergeDedupe(fanoutIDs, celebIDs)
	if len(allIDs) == 0 {
		// No fanout entries yet (new user, no follows, or table freshly migrated with no
		// backfill). Fall back to a generic recent-posts feed so the screen is never blank.
		fallbackFilter := &models.FeedFilter{
			SortBy: "recent",
			Limit:  filter.Limit,
			Cursor: filter.Cursor,
		}
		posts, _, err := s.GetFeed(ctx, fallbackFilter, &viewerID)
		if err != nil {
			return []*models.PostResponse{}, nil, nil
		}
		var nextCursor *time.Time
		if len(posts) == filter.Limit && len(posts) > 0 {
			t := posts[len(posts)-1].CreatedAt
			nextCursor = &t
		}
		return posts, nextCursor, nil
	}

	posts, err := s.postRepo.GetPostsByIDs(ctx, allIDs)
	if err != nil {
		return nil, nil, utils.NewInternalError("Failed to hydrate feed posts", err)
	}

	// Suppress unpromoted SELL posts that may exist in user_feeds from
	// before the fan-out exclusion shipped. Promoted SELL still pass.
	if filter.HideUnpromotedSell {
		filtered := posts[:0]
		for _, p := range posts {
			if p.Type == models.PostTypeSell && !p.IsPromoted {
				continue
			}
			filtered = append(filtered, p)
		}
		posts = filtered
	}

	// Sort merged result by recency (sources may be interleaved)
	sort.Slice(posts, func(i, j int) bool {
		return posts[i].CreatedAt.After(posts[j].CreatedAt)
	})
	if len(posts) > filter.Limit {
		posts = posts[:filter.Limit]
	}

	enrichedPosts := s.enrichPostsBatch(ctx, posts, &viewerID)

	var nextCursor *time.Time
	if len(posts) == filter.Limit {
		if lastCursor != nil {
			nextCursor = lastCursor
		} else if len(enrichedPosts) > 0 {
			t := enrichedPosts[len(enrichedPosts)-1].CreatedAt
			nextCursor = &t
		}
	}
	return enrichedPosts, nextCursor, nil
}

// mergeDedupe merges two string slices, preserving order and eliminating duplicates.
func mergeDedupe(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, id := range append(a, b...) {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

// enrichPostsBatch enriches a slice of posts with author, business, attachments,
// category, engagement status, and event interest using batch queries — replacing
// the per-post N+1 calls in enrichPost. Total queries are bounded (≤6) regardless
// of len(posts).
//
// Returns responses in the same order as the input. Posts that fail enrichment
// (e.g., missing author) are still returned with whatever fields could be filled.
func (s *PostService) enrichPostsBatch(ctx context.Context, posts []*models.Post, viewerID *string) []*models.PostResponse {
	if len(posts) == 0 {
		return nil
	}

	// Collect ID sets in one pass.
	postIDs := make([]string, 0, len(posts))
	userIDSet := make(map[string]struct{})
	businessIDSet := make(map[string]struct{})
	categoryIDSet := make(map[string]struct{})
	eventPostIDs := make([]string, 0)

	for _, p := range posts {
		postIDs = append(postIDs, p.ID)
		if p.UserID != nil && *p.UserID != "" {
			userIDSet[*p.UserID] = struct{}{}
		}
		if p.BusinessID != nil && *p.BusinessID != "" {
			businessIDSet[*p.BusinessID] = struct{}{}
		}
		if p.Type == models.PostTypeSell && p.CategoryID != nil && *p.CategoryID != "" {
			categoryIDSet[*p.CategoryID] = struct{}{}
		}
		if p.Type == models.PostTypeEvent {
			eventPostIDs = append(eventPostIDs, p.ID)
		}
	}

	userIDs := setToSlice(userIDSet)
	businessIDs := setToSlice(businessIDSet)
	categoryIDs := setToSlice(categoryIDSet)

	// Bulk-fetch related data. Errors are logged but non-fatal: each piece
	// degrades gracefully (post still returned with what we have).
	profilesByID := make(map[string]*models.Profile, len(userIDs))
	if len(userIDs) > 0 {
		profiles, err := s.userRepo.GetProfilesByUserIDs(ctx, userIDs)
		if err != nil {
			s.logger.Warn("enrichPostsBatch: failed to load profiles", zap.Error(err))
		} else {
			for _, p := range profiles {
				profilesByID[p.ID] = p
			}
		}
	}

	businessesByID := make(map[string]*models.BusinessProfile, len(businessIDs))
	if len(businessIDs) > 0 {
		businesses, err := s.businessRepo.GetByIDs(ctx, businessIDs)
		if err != nil {
			s.logger.Warn("enrichPostsBatch: failed to load businesses", zap.Error(err))
		} else {
			for _, b := range businesses {
				businessesByID[b.ID] = b
			}
		}
	}

	categoriesByID := make(map[string]*models.SellCategory, len(categoryIDs))
	if len(categoryIDs) > 0 {
		cats, err := s.categoryRepo.GetByIDs(ctx, categoryIDs)
		if err != nil {
			s.logger.Warn("enrichPostsBatch: failed to load categories", zap.Error(err))
		} else {
			for _, c := range cats {
				categoriesByID[c.ID] = c
			}
		}
	}

	attachmentsByPostID, err := s.postRepo.GetAttachmentsByPostIDs(ctx, postIDs)
	if err != nil {
		s.logger.Warn("enrichPostsBatch: failed to load attachments", zap.Error(err))
		attachmentsByPostID = map[string][]*models.Attachment{}
	}

	// Engagement + event interest scoped to viewer.
	var likedSet, bookmarkedSet map[string]struct{}
	interestsByPostID := map[string]*models.EventInterest{}
	if viewerID != nil && *viewerID != "" {
		likedSet, bookmarkedSet, err = s.postRepo.GetEngagementStatusBatch(ctx, *viewerID, postIDs)
		if err != nil {
			s.logger.Warn("enrichPostsBatch: failed to load engagement", zap.Error(err))
			likedSet, bookmarkedSet = map[string]struct{}{}, map[string]struct{}{}
		}
		if len(eventPostIDs) > 0 {
			interestsByPostID, err = s.eventRepo.GetUserInterestsByPostIDs(ctx, *viewerID, eventPostIDs)
			if err != nil {
				s.logger.Warn("enrichPostsBatch: failed to load event interests", zap.Error(err))
				interestsByPostID = map[string]*models.EventInterest{}
			}
		}
	}

	bucket := s.storageBucketName
	if bucket == "" {
		bucket = "hamsaya-uploads"
	}

	out := make([]*models.PostResponse, 0, len(posts))
	for _, post := range posts {
		response := s.buildPostResponse(post, viewerID, profilesByID, businessesByID, categoriesByID, attachmentsByPostID, likedSet, bookmarkedSet, interestsByPostID, bucket)

		// OriginalPost (share) — keep per-post fetch since depth=1 and feed shares
		// are sparse. Hot path optimization left for a follow-up.
		if post.OriginalPostID != nil && *post.OriginalPostID != "" {
			if originalPost, oerr := s.postRepo.GetByID(ctx, *post.OriginalPostID); oerr == nil && s.canViewAudience(ctx, originalPost, viewerID) {
				if enrichedOriginal, eerr := s.enrichPostSimple(ctx, originalPost, viewerID); eerr == nil {
					response.OriginalPost = enrichedOriginal
				}
			}
		}

		out = append(out, response)
	}

	return out
}

// buildPostResponse populates a PostResponse from pre-fetched lookup maps.
// All map lookups are O(1); no DB calls happen inside.
func (s *PostService) buildPostResponse(
	post *models.Post,
	viewerID *string,
	profilesByID map[string]*models.Profile,
	businessesByID map[string]*models.BusinessProfile,
	categoriesByID map[string]*models.SellCategory,
	attachmentsByPostID map[string][]*models.Attachment,
	likedSet map[string]struct{},
	bookmarkedSet map[string]struct{},
	interestsByPostID map[string]*models.EventInterest,
	bucket string,
) *models.PostResponse {
	response := &models.PostResponse{
		ID:            post.ID,
		Slug:          models.PublicPostSlug(post.ID, post.Title),
		Type:          post.Type,
		Title:         post.Title,
		Description:   post.Description,
		Visibility:    post.Visibility,
		Status:        post.Status,
		UserID:        post.UserID,
		BusinessID:    post.BusinessID,
		TotalComments: post.TotalComments,
		TotalLikes:    post.TotalLikes,
		TotalShares:   post.TotalShares,
		CreatedAt:     post.CreatedAt,
		UpdatedAt:     post.UpdatedAt,
	}

	if post.UserID != nil {
		if profile, ok := profilesByID[*post.UserID]; ok {
			avatarColor := profile.AvatarColor
			if avatarColor == nil || *avatarColor == "" {
				c := models.DefaultAvatarColorForProfile(profile.ID)
				avatarColor = &c
			}
			response.Author = &models.AuthorInfo{
				UserID:       *post.UserID,
				FirstName:    profile.FirstName,
				LastName:     profile.LastName,
				FullName:     profile.FullName(),
				Avatar:       profile.Avatar,
				AvatarColor:  avatarColor,
				Province:     profile.Province,
				District:     profile.District,
				Neighborhood: profile.Neighborhood,
			}
		}
	}

	var fetchedBusiness *models.BusinessProfile
	if post.BusinessID != nil && *post.BusinessID != "" {
		if business, ok := businessesByID[*post.BusinessID]; ok {
			fetchedBusiness = business
			avatarColor := business.AvatarColor
			if avatarColor == nil || *avatarColor == "" {
				c := defaultAvatarColorForBusinessID(business.ID)
				avatarColor = &c
			}
			response.Business = &models.BusinessInfo{
				BusinessID:   business.ID,
				Name:         business.Name,
				Description:  business.Description,
				PhoneNumber:  business.PhoneNumber,
				Email:        business.Email,
				Website:      business.Website,
				Avatar:       business.Avatar,
				AvatarColor:  avatarColor,
				Cover:        business.Cover,
				Province:     business.Province,
				District:     business.District,
				Neighborhood: business.Neighborhood,
				IsVerified:   business.IsVerified,
			}
		}
	}

	if atts := attachmentsByPostID[post.ID]; len(atts) > 0 {
		for _, att := range atts {
			photo := att.Photo
			photo.URL = storage.EnsureBucketInStorageURL(photo.URL, bucket)
			response.Attachments = append(response.Attachments, models.AttachmentResponse{
				ID:    att.ID,
				Photo: photo,
			})
		}
	}

	if post.Type == models.PostTypeSell {
		response.Currency = post.Currency
		response.Price = post.Price
		response.Discount = post.Discount
		response.Free = &post.Free
		response.Sold = &post.Sold
		response.IsPromoted = &post.IsPromoted
		response.CountryCode = post.CountryCode
		response.ContactNo = post.ContactNo
		response.IsLocation = &post.IsLocation
		response.ExpiredAt = post.ExpiredAt

		if post.CategoryID != nil && *post.CategoryID != "" {
			response.CategoryID = post.CategoryID
			if category, ok := categoriesByID[*post.CategoryID]; ok {
				response.Category = &models.CategoryInfo{
					ID:    category.ID,
					Name:  category.Name,
					Icon:  models.Icon{Name: category.Icon.Name, Library: category.Icon.Library},
					Color: category.Color,
				}
			}
		}
	}

	if post.Type == models.PostTypeEvent {
		response.StartDate = post.StartDate
		response.StartTime = post.StartTime
		response.EndDate = post.EndDate
		response.EndTime = post.EndTime
		response.EventState = post.EventState
		response.InterestedCount = &post.InterestedCount
		response.GoingCount = &post.GoingCount
		if interest := interestsByPostID[post.ID]; interest != nil {
			response.UserEventState = &interest.EventState
		}
	}

	if post.AddressLocation != nil && post.AddressLocation.Valid {
		response.Location = &models.LocationInfo{
			Latitude:     &post.AddressLocation.P.Y,
			Longitude:    &post.AddressLocation.P.X,
			Country:      post.Country,
			Province:     post.Province,
			District:     post.District,
			Neighborhood: post.Neighborhood,
		}
	}
	response.IsLocation = &post.IsLocation

	if viewerID != nil && *viewerID != "" {
		if _, ok := likedSet[post.ID]; ok {
			response.LikedByMe = true
		}
		if _, ok := bookmarkedSet[post.ID]; ok {
			response.BookmarkedByMe = true
		}
		if post.UserID != nil && *post.UserID == *viewerID {
			response.IsMine = true
		} else if fetchedBusiness != nil && fetchedBusiness.UserID == *viewerID {
			response.IsMine = true
		}
	}

	if viewerID == nil || *viewerID == "" {
		maskPostResponseForAnon(response)
	}

	return response
}

func setToSlice(s map[string]struct{}) []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	return out
}

// enrichPost enriches a post with author, attachments, and engagement status
func (s *PostService) enrichPost(ctx context.Context, post *models.Post, viewerID *string) (*models.PostResponse, error) {
	response := &models.PostResponse{
		ID:            post.ID,
		Slug:          models.PublicPostSlug(post.ID, post.Title),
		Type:          post.Type,
		Title:         post.Title,
		Description:   post.Description,
		Visibility:    post.Visibility,
		Status:        post.Status,
		UserID:        post.UserID,
		BusinessID:    post.BusinessID,
		TotalComments: post.TotalComments,
		TotalLikes:    post.TotalLikes,
		TotalShares:   post.TotalShares,
		CreatedAt:     post.CreatedAt,
		UpdatedAt:     post.UpdatedAt,
	}

	// Fan out the independent DB lookups (author, business, attachments)
	// so latency drops from ~sum-of-queries to ~max-of-queries. Each
	// goroutine writes to its own field; the closure over fetchedBusiness
	// is the only shared field, guarded by businessMu.
	var wg sync.WaitGroup
	var fetchedBusiness *models.BusinessProfile
	var businessMu sync.Mutex

	if post.UserID != nil {
		userID := *post.UserID
		wg.Add(1)
		go func() {
			defer wg.Done()
			profile, err := s.userRepo.GetProfileByUserID(ctx, userID)
			if err != nil {
				return
			}
			avatarColor := profile.AvatarColor
			if avatarColor == nil || *avatarColor == "" {
				c := models.DefaultAvatarColorForProfile(profile.ID)
				avatarColor = &c
			}
			response.Author = &models.AuthorInfo{
				UserID:       userID,
				FirstName:    profile.FirstName,
				LastName:     profile.LastName,
				FullName:     profile.FullName(),
				Avatar:       profile.Avatar,
				AvatarColor:  avatarColor,
				Province:     profile.Province,
				District:     profile.District,
				Neighborhood: profile.Neighborhood,
			}
		}()
	}

	if post.BusinessID != nil && *post.BusinessID != "" {
		bid := *post.BusinessID
		wg.Add(1)
		go func() {
			defer wg.Done()
			business, err := s.businessRepo.GetByID(ctx, bid)
			if err != nil {
				return
			}
			businessMu.Lock()
			fetchedBusiness = business
			businessMu.Unlock()
			avatarColor := business.AvatarColor
			if avatarColor == nil || *avatarColor == "" {
				c := defaultAvatarColorForBusinessID(business.ID)
				avatarColor = &c
			}
			response.Business = &models.BusinessInfo{
				BusinessID:   business.ID,
				Name:         business.Name,
				Description:  business.Description,
				PhoneNumber:  business.PhoneNumber,
				Email:        business.Email,
				Website:      business.Website,
				Avatar:       business.Avatar,
				AvatarColor:  avatarColor,
				Cover:        business.Cover,
				Province:     business.Province,
				District:     business.District,
				Neighborhood: business.Neighborhood,
				IsVerified:   business.IsVerified,
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		attachments, err := s.postRepo.GetAttachmentsByPostID(ctx, post.ID)
		if err != nil || len(attachments) == 0 {
			return
		}
		bucket := s.storageBucketName
		if bucket == "" {
			bucket = "hamsaya-uploads"
		}
		out := make([]models.AttachmentResponse, 0, len(attachments))
		for _, att := range attachments {
			photo := att.Photo
			photo.URL = storage.EnsureBucketInStorageURL(photo.URL, bucket)
			out = append(out, models.AttachmentResponse{
				ID:    att.ID,
				Photo: photo,
			})
		}
		response.Attachments = out
	}()

	wg.Wait()

	// Add type-specific fields
	if post.Type == models.PostTypeSell {
		response.Currency = post.Currency
		response.Price = post.Price
		response.Discount = post.Discount
		response.Free = &post.Free
		response.Sold = &post.Sold
		response.IsPromoted = &post.IsPromoted
		response.CountryCode = post.CountryCode
		response.ContactNo = post.ContactNo
		response.IsLocation = &post.IsLocation
		response.ExpiredAt = post.ExpiredAt

		// Get category info if post has a category
		if post.CategoryID != nil && *post.CategoryID != "" {
			response.CategoryID = post.CategoryID
			category, err := s.categoryRepo.GetByID(ctx, *post.CategoryID)
			if err == nil {
				response.Category = &models.CategoryInfo{
					ID:    category.ID,
					Name:  category.Name,
					Icon:  models.Icon{Name: category.Icon.Name, Library: category.Icon.Library},
					Color: category.Color,
				}
			}
		}
	}

	if post.Type == models.PostTypeEvent {
		response.StartDate = post.StartDate
		response.StartTime = post.StartTime
		response.EndDate = post.EndDate
		response.EndTime = post.EndTime
		response.EventState = post.EventState
		response.InterestedCount = &post.InterestedCount
		response.GoingCount = &post.GoingCount
		// Current user's event interest (interested/going/not_interested)
		if viewerID != nil && *viewerID != "" {
			if userInterest, err := s.eventRepo.GetUserInterest(ctx, *viewerID, post.ID); err == nil && userInterest != nil {
				response.UserEventState = &userInterest.EventState
			}
		}
	}

	// Add location info (is_location for both SELL and EVENT so discover/map work)
	if post.AddressLocation != nil && post.AddressLocation.Valid {
		response.Location = &models.LocationInfo{
			Latitude:     &post.AddressLocation.P.Y,
			Longitude:    &post.AddressLocation.P.X,
			Country:      post.Country,
			Province:     post.Province,
			District:     post.District,
			Neighborhood: post.Neighborhood,
		}
	}
	response.IsLocation = &post.IsLocation

	// Get engagement status if viewer is authenticated
	if viewerID != nil && *viewerID != "" {
		liked, bookmarked, err := s.postRepo.GetEngagementStatus(ctx, *viewerID, post.ID)
		if err == nil {
			response.LikedByMe = liked
			response.BookmarkedByMe = bookmarked
		}

		// Check if post belongs to viewer (direct or via business ownership)
		if post.UserID != nil && *post.UserID == *viewerID {
			response.IsMine = true
		} else if fetchedBusiness != nil && fetchedBusiness.UserID == *viewerID {
			response.IsMine = true
		}
	}

	// Get original post if this is a share (only 1 level deep to prevent infinite recursion)
	if post.OriginalPostID != nil && *post.OriginalPostID != "" {
		originalPost, err := s.postRepo.GetByID(ctx, *post.OriginalPostID)
		if err == nil && s.canViewAudience(ctx, originalPost, viewerID) {
			// Enrich the original post, but pass nil for depth to avoid nested original posts
			enrichedOriginal, err := s.enrichPostSimple(ctx, originalPost, viewerID)
			if err == nil {
				response.OriginalPost = enrichedOriginal
			}
		}
	}

	if viewerID == nil || *viewerID == "" {
		maskPostResponseForAnon(response)
	}

	return response, nil
}

// enrichPostSimple enriches a post with basic info without loading nested original posts
// Used for preventing infinite recursion when enriching shared posts
func (s *PostService) enrichPostSimple(ctx context.Context, post *models.Post, viewerID *string) (*models.PostResponse, error) {
	response := &models.PostResponse{
		ID:            post.ID,
		Slug:          models.PublicPostSlug(post.ID, post.Title),
		Type:          post.Type,
		Title:         post.Title,
		Description:   post.Description,
		Visibility:    post.Visibility,
		Status:        post.Status,
		UserID:        post.UserID,
		BusinessID:    post.BusinessID,
		TotalComments: post.TotalComments,
		TotalLikes:    post.TotalLikes,
		TotalShares:   post.TotalShares,
		CreatedAt:     post.CreatedAt,
		UpdatedAt:     post.UpdatedAt,
	}

	// Get author info
	if post.UserID != nil {
		profile, err := s.userRepo.GetProfileByUserID(ctx, *post.UserID)
		if err == nil {
			avatarColor := profile.AvatarColor
			if avatarColor == nil || *avatarColor == "" {
				c := models.DefaultAvatarColorForProfile(profile.ID)
				avatarColor = &c
			}
			response.Author = &models.AuthorInfo{
				UserID:       *post.UserID,
				FirstName:    profile.FirstName,
				LastName:     profile.LastName,
				FullName:     profile.FullName(),
				Avatar:       profile.Avatar,
				AvatarColor:  avatarColor,
				Province:     profile.Province,
				District:     profile.District,
				Neighborhood: profile.Neighborhood,
			}
		}
	}

	// Get business info if post is from a business
	var fetchedBusinessSimple *models.BusinessProfile
	if post.BusinessID != nil && *post.BusinessID != "" {
		business, err := s.businessRepo.GetByID(ctx, *post.BusinessID)
		if err == nil {
			fetchedBusinessSimple = business
			avatarColor := business.AvatarColor
			if avatarColor == nil || *avatarColor == "" {
				c := defaultAvatarColorForBusinessID(business.ID)
				avatarColor = &c
			}
			response.Business = &models.BusinessInfo{
				BusinessID:   business.ID,
				Name:         business.Name,
				Description:  business.Description,
				PhoneNumber:  business.PhoneNumber,
				Email:        business.Email,
				Website:      business.Website,
				Avatar:       business.Avatar,
				AvatarColor:  avatarColor,
				Cover:        business.Cover,
				Province:     business.Province,
				District:     business.District,
				Neighborhood: business.Neighborhood,
				IsVerified:   business.IsVerified,
			}
		}
	}

	// Get attachments (return full objects with IDs)
	attachments, err := s.postRepo.GetAttachmentsByPostID(ctx, post.ID)
	if err == nil && len(attachments) > 0 {
		bucket := s.storageBucketName
		if bucket == "" {
			bucket = "hamsaya-uploads"
		}
		for _, att := range attachments {
			photo := att.Photo
			photo.URL = storage.EnsureBucketInStorageURL(photo.URL, bucket)
			response.Attachments = append(response.Attachments, models.AttachmentResponse{
				ID:    att.ID,
				Photo: photo,
			})
		}
	}

	// Add type-specific fields
	if post.Type == models.PostTypeSell {
		response.Currency = post.Currency
		response.Price = post.Price
		response.Discount = post.Discount
		response.Free = &post.Free
		response.Sold = &post.Sold
		response.IsPromoted = &post.IsPromoted
		response.CountryCode = post.CountryCode
		response.ContactNo = post.ContactNo
		response.IsLocation = &post.IsLocation
		response.ExpiredAt = post.ExpiredAt

		// Get category info if post has a category
		if post.CategoryID != nil && *post.CategoryID != "" {
			response.CategoryID = post.CategoryID
			category, err := s.categoryRepo.GetByID(ctx, *post.CategoryID)
			if err == nil {
				response.Category = &models.CategoryInfo{
					ID:    category.ID,
					Name:  category.Name,
					Icon:  models.Icon{Name: category.Icon.Name, Library: category.Icon.Library},
					Color: category.Color,
				}
			}
		}
	}

	if post.Type == models.PostTypeEvent {
		response.StartDate = post.StartDate
		response.StartTime = post.StartTime
		response.EndDate = post.EndDate
		response.EndTime = post.EndTime
		response.EventState = post.EventState
		response.InterestedCount = &post.InterestedCount
		response.GoingCount = &post.GoingCount
		// Current user's event interest (interested/going/not_interested)
		if viewerID != nil && *viewerID != "" {
			if userInterest, err := s.eventRepo.GetUserInterest(ctx, *viewerID, post.ID); err == nil && userInterest != nil {
				response.UserEventState = &userInterest.EventState
			}
		}
	}

	// Add location info (is_location for both SELL and EVENT so discover/map work)
	if post.AddressLocation != nil && post.AddressLocation.Valid {
		response.Location = &models.LocationInfo{
			Latitude:     &post.AddressLocation.P.Y,
			Longitude:    &post.AddressLocation.P.X,
			Country:      post.Country,
			Province:     post.Province,
			District:     post.District,
			Neighborhood: post.Neighborhood,
		}
	}
	response.IsLocation = &post.IsLocation

	// Get engagement status if viewer is authenticated
	if viewerID != nil && *viewerID != "" {
		liked, bookmarked, err := s.postRepo.GetEngagementStatus(ctx, *viewerID, post.ID)
		if err == nil {
			response.LikedByMe = liked
			response.BookmarkedByMe = bookmarked
		}

		// Check if post belongs to viewer (direct or via business ownership)
		if post.UserID != nil && *post.UserID == *viewerID {
			response.IsMine = true
		} else if fetchedBusinessSimple != nil && fetchedBusinessSimple.UserID == *viewerID {
			response.IsMine = true
		}
	}

	// Note: OriginalPost is NOT enriched here to prevent infinite recursion

	if viewerID == nil || *viewerID == "" {
		maskPostResponseForAnon(response)
	}

	return response, nil
}

// sendPostNotification fires a notification for the post owner when someone likes or shares the post.
// If the post belongs to a business, data.business_id is set so it only appears in business notifications.
// notifySellSoldToBookmarkers tells everyone who saved a SELL listing that it
// was just sold. Actor-less system notification (no actor_id, so the global
// self-guard doesn't apply); the seller themself is skipped.
func (s *PostService) notifySellSoldToBookmarkers(post *models.Post) {
	postID := post.ID
	sellerID := ""
	if post.UserID != nil {
		sellerID = *post.UserID
	}
	itemTitle := "An item"
	if post.Title != nil && strings.TrimSpace(*post.Title) != "" {
		itemTitle = "\"" + strings.TrimSpace(*post.Title) + "\""
	}

	bgtasks.Submit(func(taskCtx context.Context) {
		bookmarkers, err := s.postRepo.GetBookmarkerIDs(taskCtx, postID)
		if err != nil {
			s.logger.Warn("Failed to load bookmarkers for sold notification",
				zap.String("post_id", postID), zap.Error(err))
			return
		}
		title := "Item sold"
		msg := fmt.Sprintf("%s you saved has been sold.", itemTitle)
		for _, uid := range bookmarkers {
			if uid == sellerID {
				continue
			}
			_, _ = s.notificationService.CreateNotification(taskCtx, &models.CreateNotificationRequest{
				UserID:  uid,
				Type:    models.NotificationTypeSellSold,
				Title:   &title,
				Message: &msg,
				Data: map[string]interface{}{
					"type":      string(models.NotificationTypeSellSold),
					"post_id":   postID,
					"post_type": "SELL",
				},
			})
		}
	})
}

func (s *PostService) sendPostNotification(ctx context.Context, actorUserID, recipientUserID, postID string, notifType models.NotificationType, action string) {
	actorName := ""
	var actorAvatar interface{}
	var actorAvatarColor string
	if actor, err := s.userRepo.GetProfileByUserID(ctx, actorUserID); err == nil {
		if name := actor.FullName(); name != "" {
			actorName = name
		}
		actorAvatar = actor.Avatar
		if actor.AvatarColor != nil && *actor.AvatarColor != "" {
			actorAvatarColor = *actor.AvatarColor
		}
	} else {
		s.logger.Warn("Failed to get actor profile for notification, using fallback", zap.Error(err), zap.String("actor_user_id", actorUserID))
	}
	title := strings.TrimSpace(actorName + " " + action)
	msg := title
	data := map[string]interface{}{
		"actor_id":           actorUserID,
		"actor_name":         actorName,
		"actor_avatar":       actorAvatar,
		"actor_avatar_color": actorAvatarColor,
		"post_id":            postID,
	}
	if post, err := s.postRepo.GetByID(ctx, postID); err == nil {
		data["post_type"] = strings.ToUpper(string(post.Type))
		if post.BusinessID != nil && *post.BusinessID != "" {
			data["business_id"] = *post.BusinessID
		}
	}
	_, _ = s.notificationService.CreateNotification(ctx, &models.CreateNotificationRequest{
		UserID:  recipientUserID,
		Type:    notifType,
		Title:   &title,
		Message: &msg,
		Data:    data,
	})
}

const _newPostNotifyBatchSize = 300

// notifyFollowersOfNewPost notifies all followers of the user or business when a new post is created.
func (s *PostService) notifyFollowersOfNewPost(ctx context.Context, postID, posterUserID string, businessID *string) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("notifyFollowersOfNewPost panic", zap.Any("panic", r), zap.String("post_id", postID))
		}
	}()

	businessIDVal := ""
	if businessID != nil {
		businessIDVal = *businessID
	}
	s.logger.Info("New post: notifying followers",
		zap.String("post_id", postID),
		zap.String("poster_user_id", posterUserID),
		zap.String("business_id", businessIDVal))

	if s.notificationService == nil {
		s.logger.Warn("notificationService is nil, skipping new post notifications")
		return
	}

	actorName := ""
	var actorAvatar interface{}
	var actorAvatarColor string
	var posterProvince, posterDistrict, posterNeighborhood string
	if actor, err := s.userRepo.GetProfileByUserID(ctx, posterUserID); err == nil {
		if name := actor.FullName(); name != "" {
			actorName = name
		}
		actorAvatar = actor.Avatar
		if actor.AvatarColor != nil && *actor.AvatarColor != "" {
			actorAvatarColor = *actor.AvatarColor
		}
		if actor.Province != nil {
			posterProvince = *actor.Province
		}
		if actor.District != nil {
			posterDistrict = *actor.District
		}
		if actor.Neighborhood != nil {
			posterNeighborhood = *actor.Neighborhood
		}
	}

	displayName := actorName
	if businessID != nil && *businessID != "" {
		if biz, err := s.businessRepo.GetByID(ctx, *businessID); err == nil && biz.Name != "" {
			displayName = biz.Name
		}
	}

	title := strings.TrimSpace(displayName + " posted")
	msg := title
	data := map[string]interface{}{
		"actor_id":           posterUserID,
		"actor_name":         displayName,
		"actor_avatar":       actorAvatar,
		"actor_avatar_color": actorAvatarColor,
		"post_id":            postID,
	}
	if post, err := s.postRepo.GetByID(ctx, postID); err == nil {
		data["post_type"] = strings.ToUpper(string(post.Type))
	}
	if businessID != nil && *businessID != "" {
		data["business_id"] = *businessID
	}

	var followerIDs []string
	if businessID != nil && *businessID != "" {
		offset := 0
		for {
			ids, err := s.businessRepo.GetFollowers(ctx, *businessID, _newPostNotifyBatchSize, offset)
			if err != nil {
				s.logger.Warn("GetFollowers (business) failed", zap.String("business_id", *businessID), zap.Error(err))
				break
			}
			if len(ids) == 0 {
				break
			}
			followerIDs = append(followerIDs, ids...)
			if len(ids) < _newPostNotifyBatchSize {
				break
			}
			offset += _newPostNotifyBatchSize
		}
		s.logger.Info("New post: business followers loaded",
			zap.String("post_id", postID),
			zap.String("business_id", *businessID),
			zap.Int("count", len(followerIDs)))
	} else {
		offset := 0
		for {
			follows, err := s.relationshipsRepo.GetFollowers(ctx, posterUserID, _newPostNotifyBatchSize, offset)
			if err != nil {
				s.logger.Warn("GetFollowers (user) failed", zap.String("user_id", posterUserID), zap.Error(err))
				break
			}
			if len(follows) == 0 {
				break
			}
			for _, f := range follows {
				followerIDs = append(followerIDs, f.FollowerID)
			}
			if len(follows) < _newPostNotifyBatchSize {
				break
			}
			offset += _newPostNotifyBatchSize
		}
		s.logger.Info("New post: user followers loaded",
			zap.String("post_id", postID),
			zap.String("poster_user_id", posterUserID),
			zap.Int("count", len(followerIDs)))
	}

	// Recipient set: followers plus, for personal (non-business) posts, everyone
	// in the poster's neighborhood. Using a set guarantees a neighbor who also
	// follows the poster receives exactly one notification.
	recipients := make(map[string]struct{}, len(followerIDs))
	for _, id := range followerIDs {
		if id != "" && id != posterUserID {
			recipients[id] = struct{}{}
		}
	}

	if (businessID == nil || *businessID == "") && strings.TrimSpace(posterNeighborhood) != "" {
		neighborCount := 0
		offset := 0
		for {
			ids, err := s.userRepo.GetUserIDsByNeighborhood(ctx, posterProvince, posterDistrict, posterNeighborhood, posterUserID, _newPostNotifyBatchSize, offset)
			if err != nil {
				s.logger.Warn("GetUserIDsByNeighborhood failed",
					zap.String("poster_user_id", posterUserID), zap.Error(err))
				break
			}
			if len(ids) == 0 {
				break
			}
			for _, id := range ids {
				if id != "" && id != posterUserID {
					recipients[id] = struct{}{}
				}
			}
			neighborCount += len(ids)
			if len(ids) < _newPostNotifyBatchSize {
				break
			}
			offset += _newPostNotifyBatchSize
		}
		s.logger.Info("New post: neighborhood members loaded",
			zap.String("post_id", postID),
			zap.String("neighborhood", posterNeighborhood),
			zap.Int("count", neighborCount))
	}

	sent := 0
	for recipientID := range recipients {
		_, err := s.notificationService.CreateNotification(ctx, &models.CreateNotificationRequest{
			UserID:  recipientID,
			Type:    models.NotificationTypeNewPost,
			Title:   &title,
			Message: &msg,
			Data:    data,
		})
		if err != nil {
			s.logger.Warn("CreateNotification (NEW_POST) failed", zap.String("recipient_id", recipientID), zap.Error(err))
			continue
		}
		sent++
	}
	s.logger.Info("New post: notifications sent", zap.String("post_id", postID), zap.Int("sent", sent))
}

// validatePostRequest validates post creation request
func (s *PostService) validatePostRequest(req *models.CreatePostRequest) error {
	// VIEW_ONLY visibility is only allowed for FEED posts
	if req.Visibility == models.VisibilityViewOnly && req.Type != models.PostTypeFeed {
		return utils.NewBadRequestError("View only visibility is only allowed for feed posts", nil)
	}
	switch req.Type {
	case models.PostTypeSell:
		if req.Title == nil || *req.Title == "" {
			return utils.NewBadRequestError("Title is required for sell posts", nil)
		}
		if req.Price == nil && (req.Free == nil || !*req.Free) {
			return utils.NewBadRequestError("Price is required for sell posts (or mark as free)", nil)
		}
	case models.PostTypeEvent:
		if req.Title == nil || *req.Title == "" {
			return utils.NewBadRequestError("Title is required for event posts", nil)
		}
		if req.StartDate == nil {
			return utils.NewBadRequestError("Start date is required for event posts", nil)
		}
	case models.PostTypePull:
		if req.Description == nil || *req.Description == "" {
			return utils.NewBadRequestError("Description is required for pull posts", nil)
		}
		// Check both poll formats (poll_options or poll.options)
		pollOptionsCount := len(req.PollOptions)
		if req.Poll != nil {
			pollOptionsCount = len(req.Poll.Options)
		}
		if pollOptionsCount < 2 {
			return utils.NewBadRequestError("Poll options are required for pull posts (minimum 2 options)", nil)
		}
		if pollOptionsCount > 10 {
			return utils.NewBadRequestError("Maximum 10 poll options allowed", nil)
		}
	case models.PostTypeFeed:
		if req.Description == nil || *req.Description == "" {
			return utils.NewBadRequestError("Description is required for feed posts", nil)
		}
	}

	return nil
}

// ResellPost reactivates an expired SELL post owned by userID.
// It sets status=true, sold=false, and resets expired_at to 30 days from now so the
// post is live again and the expiry job will re-evaluate it after the new window.
func (s *PostService) ResellPost(ctx context.Context, postID, userID string) (*models.PostResponse, error) {
	post, err := s.postRepo.GetByID(ctx, postID)
	if err != nil {
		return nil, utils.NewNotFoundError("Post not found", err)
	}

	if post.UserID == nil || *post.UserID != userID {
		return nil, utils.NewForbiddenError("You don't have permission to resell this post", nil)
	}

	if post.Type != models.PostTypeSell {
		return nil, utils.NewBadRequestError("Only sell posts can be resold", nil)
	}

	if err := s.postRepo.ReactivateSellPost(ctx, postID); err != nil {
		return nil, utils.NewInternalError("Failed to resell post", err)
	}

	// Reload so the response reflects the DB state (updated status, sold, expired_at).
	post, err = s.postRepo.GetByID(ctx, postID)
	if err != nil {
		return nil, utils.NewInternalError("Failed to reload post after resell", err)
	}

	s.logger.Info("Sell post resold",
		zap.String("post_id", postID),
		zap.String("user_id", userID),
	)

	return s.enrichPost(ctx, post, &userID)
}

// ProcessExpiredSellPosts finds all SELL posts that have passed their expiry date without
// being sold, sends a SELL_EXPIRED push notification to each owner, then deactivates the posts
// so they no longer appear in feeds. Returns the number of posts processed.
func (s *PostService) ProcessExpiredSellPosts(ctx context.Context) (int, error) {
	now := time.Now()

	posts, err := s.postRepo.ListExpiredSellPostsNeedingNotification(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("failed to list expired sell posts: %w", err)
	}

	if len(posts) == 0 {
		return 0, nil
	}

	expiredIDs := make([]string, 0, len(posts))
	for _, post := range posts {
		if post.UserID == nil {
			continue
		}

		title := "Your listing has expired"
		var body string
		if post.Title != nil && *post.Title != "" {
			body = fmt.Sprintf("Your sell listing \"%s\" has expired. Mark it as sold or repost it.", *post.Title)
		} else {
			body = "One of your sell listings has expired. Mark it as sold or repost it."
		}

		notifType := models.NotificationTypeSellExpired
		_, notifErr := s.notificationService.CreateNotification(ctx, &models.CreateNotificationRequest{
			UserID:  *post.UserID,
			Type:    notifType,
			Title:   &title,
			Message: &body,
			Data: map[string]interface{}{
				"post_id": post.ID,
				"type":    string(notifType),
			},
		})
		if notifErr != nil {
			s.logger.Warn("Failed to send SELL_EXPIRED notification",
				zap.String("post_id", post.ID),
				zap.String("user_id", *post.UserID),
				zap.Error(notifErr),
			)
			// Do not skip deactivation — still deactivate the post even if notification fails.
		}

		expiredIDs = append(expiredIDs, post.ID)
	}

	if len(expiredIDs) > 0 {
		if err := s.postRepo.MarkSellPostsExpired(ctx, expiredIDs); err != nil {
			s.logger.Error("Failed to deactivate expired sell posts", zap.Error(err))
			return len(expiredIDs), fmt.Errorf("failed to deactivate expired sell posts: %w", err)
		}
	}

	s.logger.Info("Expired sell posts processed",
		zap.Int("count", len(expiredIDs)),
	)
	return len(expiredIDs), nil
}

// maskPostResponseForAnon strips PII that unauthenticated callers must not
// scrape from the public read endpoints: seller phone numbers and precise
// coordinates. Coordinates are rounded to 2 decimals (~1 km) so map browsing
// stays useful without exposing an exact home/shop pin. Client-side gating
// is cosmetic — this is the real boundary.
func maskPostResponseForAnon(response *models.PostResponse) {
	response.CountryCode = nil
	response.ContactNo = nil
	if response.Location != nil && response.Location.Latitude != nil && response.Location.Longitude != nil {
		lat := math.Round(*response.Location.Latitude*100) / 100
		lng := math.Round(*response.Location.Longitude*100) / 100
		response.Location.Latitude = &lat
		response.Location.Longitude = &lng
	}
	if response.Business != nil {
		response.Business.PhoneNumber = nil
		response.Business.Email = nil
	}
}
