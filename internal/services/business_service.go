package services

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/repositories"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/bgtasks"
	"github.com/hamsaya/backend/pkg/cache"
	"github.com/hamsaya/backend/pkg/geocoding"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
)

// businessProfileTTL is the cache lifetime for the enriched business
// profile response. 5 minutes is a calculated trade-off: short enough
// that follow-count / view-count drift on the detail page stays minor,
// long enough that the public-facing business page (the hottest
// authenticated read in the app) hits Postgres at most every 5 minutes
// per (business, viewer) pair. Mutations (UpdateBusiness, DeleteBusiness,
// status change, follow/unfollow) eagerly bust by business id, so the
// 5-minute window only matters for passive drift, not user-driven edits.
const businessProfileTTL = 5 * time.Minute

// BusinessService handles business profile operations
type BusinessService struct {
	businessRepo        repositories.BusinessRepository
	userRepo            repositories.UserRepository
	notificationService *NotificationService
	logger              *zap.Logger
	cache               *cache.Cache // optional; nil = no caching
}

// NewBusinessService creates a new business service
func NewBusinessService(
	businessRepo repositories.BusinessRepository,
	userRepo repositories.UserRepository,
	notificationService *NotificationService,
	logger *zap.Logger,
) *BusinessService {
	return &BusinessService{
		businessRepo:        businessRepo,
		userRepo:            userRepo,
		notificationService: notificationService,
		logger:              logger,
	}
}

// WithCache attaches a cache namespace. Call once at startup. Optional —
// when not called, every read hits Postgres (current behavior).
func (s *BusinessService) WithCache(c *cache.Cache) *BusinessService {
	s.cache = c
	return s
}

// businessCacheKey produces a per-viewer key. Anonymous viewers share
// the same cached payload ("anon"); authenticated viewers each get their
// own slot because the enriched response includes per-viewer fields
// (is_following).
func businessCacheKey(businessID string, viewerID *string) string {
	v := "anon"
	if viewerID != nil && *viewerID != "" {
		v = *viewerID
	}
	return businessID + ":" + v
}

// invalidateBusinessCache drops every cached variant for a business id.
// Called after every mutation so the next read picks up fresh data.
func (s *BusinessService) invalidateBusinessCache(ctx context.Context, businessID string) {
	if s.cache == nil {
		return
	}
	s.cache.DelPattern(ctx, businessID+":*")
}

// CreateBusiness creates a new business profile
// CreateBusinessAsAdmin creates a business owned by ownerID after verifying
// that the owner user exists. Used by the admin panel so staff can register a
// business on behalf of a member.
func (s *BusinessService) CreateBusinessAsAdmin(ctx context.Context, ownerID string, req *models.CreateBusinessRequest) (*models.BusinessResponse, error) {
	if _, err := s.userRepo.GetByID(ctx, ownerID); err != nil {
		return nil, utils.NewNotFoundError("Owner user not found", err)
	}
	return s.CreateBusiness(ctx, ownerID, req)
}

func (s *BusinessService) CreateBusiness(ctx context.Context, userID string, req *models.CreateBusinessRequest) (*models.BusinessResponse, error) {
	// Create business profile
	businessID := uuid.New().String()
	now := time.Now()

	business := &models.BusinessProfile{
		ID:             businessID,
		UserID:         userID,
		Name:           req.Name,
		LicenseNo:      req.LicenseNo,
		Description:    req.Description,
		Address:        req.Address,
		PhoneNumber:    req.PhoneNumber,
		Email:          req.Email,
		Website:        req.Website,
		Status:         true,
		AdditionalInfo: req.AdditionalInfo,
		AvatarColor:    req.AvatarColor,
		Country:        req.Country,
		Province:       req.Province,
		District:       req.District,
		Neighborhood:   req.Neighborhood,
		ShowLocation:   true,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	// Set show location if provided
	if req.ShowLocation != nil {
		business.ShowLocation = *req.ShowLocation
	}

	// Handle location
	if req.Latitude != nil && req.Longitude != nil {
		business.AddressLocation = &pgtype.Point{
			P:     pgtype.Vec2{X: *req.Longitude, Y: *req.Latitude},
			Valid: true,
		}
	}

	// Create business in database
	if err := s.businessRepo.Create(ctx, business); err != nil {
		s.logger.Error("Failed to create business", zap.String("user_id", userID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to create business", err)
	}

	// Add categories if provided (category_ids and/or category_names)
	var finalCategoryIDs []string
	seen := make(map[string]bool)
	if len(req.CategoryIDs) > 0 {
		for _, id := range req.CategoryIDs {
			if id != "" && !seen[id] {
				seen[id] = true
				finalCategoryIDs = append(finalCategoryIDs, id)
			}
		}
	}
	if len(req.CategoryNames) > 0 {
		for _, name := range req.CategoryNames {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			id, err := s.businessRepo.GetOrCreateCategoryByName(ctx, name)
			if err != nil {
				s.logger.Warn("GetOrCreateCategoryByName failed", zap.String("name", name), zap.Error(err))
				continue
			}
			if !seen[id] {
				seen[id] = true
				finalCategoryIDs = append(finalCategoryIDs, id)
			}
		}
	}
	if len(finalCategoryIDs) > 0 {
		if err := s.businessRepo.AddCategories(ctx, businessID, finalCategoryIDs); err != nil {
			s.logger.Error("Failed to add business categories", zap.String("business_id", businessID), zap.Error(err))
			// Continue - don't fail the whole operation
		}
	}

	s.logger.Info("Business created",
		zap.String("business_id", businessID),
		zap.String("user_id", userID),
	)

	// Return enriched business (ensure avatar_color is in response when we sent it)
	resp, err := s.GetBusiness(ctx, businessID, &userID)
	if err != nil {
		return nil, err
	}
	if resp.AvatarColor == nil && req.AvatarColor != nil {
		resp.AvatarColor = req.AvatarColor
	}
	return resp, nil
}

// GetBusiness gets a business profile by ID.
// If status is false (not visible to others), only the owner can view; others get 404.
func (s *BusinessService) GetBusiness(ctx context.Context, businessID string, viewerID *string) (*models.BusinessResponse, error) {
	cacheKey := businessCacheKey(businessID, viewerID)

	// Try cache first. A hit still triggers the async view increment for
	// non-owners, so analytics stay accurate even when Postgres is bypassed.
	if s.cache != nil {
		var cached models.BusinessResponse
		if hit, _ := s.cache.Get(ctx, cacheKey, &cached); hit {
			// Visibility check uses the cached Status; same semantics as
			// the post-fetch check below.
			if !cached.Status {
				isOwner := viewerID != nil && *viewerID == cached.UserID
				if !isOwner {
					return nil, utils.NewNotFoundError("Business not found", nil)
				}
			}
			isOwnerCached := viewerID != nil && *viewerID == cached.UserID
			if !isOwnerCached {
				bgtasks.Submit(func(taskCtx context.Context) {
					_ = s.businessRepo.IncrementViews(taskCtx, businessID)
				})
			}
			return &cached, nil
		}
	}

	// Get business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		s.logger.Warn("Business not found", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewNotFoundError("Business not found", err)
	}

	// If business is not visible to others, only owner can view
	if !business.Status {
		isOwner := viewerID != nil && *viewerID == business.UserID
		if !isOwner {
			return nil, utils.NewNotFoundError("Business not found", nil)
		}
	}

	// Increment view count for non-owner viewers.
	// Intentionally uses context.Background so the count update outlives the
	// request — the user does not need to wait for it, and a request-scoped
	// context would cancel mid-write whenever the client disconnects.
	isOwner := viewerID != nil && *viewerID == business.UserID
	if !isOwner {
		bgtasks.Submit(func(taskCtx context.Context) {
			_ = s.businessRepo.IncrementViews(taskCtx, businessID)
		})
	}

	// Enrich business
	resp, err := s.enrichBusiness(ctx, business, viewerID)
	if err != nil {
		return nil, err
	}
	if s.cache != nil && resp != nil {
		_ = s.cache.Set(ctx, cacheKey, resp, businessProfileTTL)
	}
	return resp, nil
}

// GetUserBusinesses gets all businesses for a user
func (s *BusinessService) GetUserBusinesses(ctx context.Context, userID string, limit, offset int) ([]*models.BusinessResponse, error) {
	// Get businesses
	businesses, err := s.businessRepo.GetByUserID(ctx, userID, limit, offset)
	if err != nil {
		s.logger.Error("Failed to get user businesses", zap.String("user_id", userID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get businesses", err)
	}

	// Enrich businesses
	var enrichedBusinesses []*models.BusinessResponse
	for _, business := range businesses {
		enriched, err := s.enrichBusiness(ctx, business, &userID)
		if err != nil {
			s.logger.Warn("Failed to enrich business", zap.String("business_id", business.ID), zap.Error(err))
			continue
		}
		enrichedBusinesses = append(enrichedBusinesses, enriched)
	}

	return enrichedBusinesses, nil
}

// UpdateBusiness updates a business profile
func (s *BusinessService) UpdateBusiness(ctx context.Context, businessID, userID string, req *models.UpdateBusinessRequest) (*models.BusinessResponse, error) {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return nil, utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return nil, utils.NewUnauthorizedError("You don't have permission to update this business", nil)
	}

	// Update fields
	if req.Name != nil {
		business.Name = *req.Name
	}
	if req.LicenseNo != nil {
		business.LicenseNo = req.LicenseNo
	}
	if req.Description != nil {
		business.Description = req.Description
	}
	if req.Address != nil {
		business.Address = req.Address
	}
	if req.PhoneNumber != nil {
		business.PhoneNumber = req.PhoneNumber
	}
	if req.Email != nil {
		business.Email = req.Email
	}
	if req.Website != nil {
		business.Website = req.Website
	}
	if req.AdditionalInfo != nil {
		business.AdditionalInfo = req.AdditionalInfo
	}
	if req.Status != nil {
		business.Status = *req.Status
	}
	if req.Country != nil {
		business.Country = req.Country
	}
	if req.Province != nil {
		business.Province = req.Province
	}
	if req.District != nil {
		business.District = req.District
	}
	if req.Neighborhood != nil {
		business.Neighborhood = req.Neighborhood
	}
	if req.ShowLocation != nil {
		business.ShowLocation = *req.ShowLocation
	}
	if req.AvatarColor != nil {
		business.AvatarColor = req.AvatarColor
	}

	// Handle location update
	if req.Latitude != nil && req.Longitude != nil {
		business.AddressLocation = &pgtype.Point{
			P:     pgtype.Vec2{X: *req.Longitude, Y: *req.Latitude},
			Valid: true,
		}
		// Use client-supplied address if present; otherwise reverse-geocode
		clientSentAddress := req.Country != nil || req.Province != nil || req.District != nil || req.Neighborhood != nil
		if !clientSentAddress {
			rev, err := geocoding.ReverseGeocode(ctx, *req.Latitude, *req.Longitude)
			if err != nil {
				s.logger.Warn("Reverse geocode failed", zap.Float64("lat", *req.Latitude), zap.Float64("lng", *req.Longitude), zap.Error(err))
			} else if rev != nil {
				business.Country = stringPtr(rev.Country)
				business.Province = stringPtr(rev.Province)
				business.District = stringPtr(rev.District)
				business.Neighborhood = stringPtr(rev.Neighborhood)
			} else {
				business.Country, business.Province, business.District, business.Neighborhood = nil, nil, nil, nil
			}
		}
	}

	business.UpdatedAt = time.Now()

	// Update in database
	if err := s.businessRepo.Update(ctx, business); err != nil {
		s.logger.Error("Failed to update business", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to update business", err)
	}

	// Update categories if provided (category_ids and/or category_names)
	if len(req.CategoryIDs) > 0 || len(req.CategoryNames) > 0 {
		// Remove existing categories
		if err := s.businessRepo.RemoveCategories(ctx, businessID); err != nil {
			s.logger.Error("Failed to remove business categories", zap.String("business_id", businessID), zap.Error(err))
		}

		// Build final list: existing IDs + get-or-create from names
		seen := make(map[string]bool)
		var finalIDs []string
		if req.CategoryIDs != nil {
			for _, id := range req.CategoryIDs {
				if id != "" && !seen[id] {
					seen[id] = true
					finalIDs = append(finalIDs, id)
				}
			}
		}
		if req.CategoryNames != nil {
			for _, name := range req.CategoryNames {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				id, err := s.businessRepo.GetOrCreateCategoryByName(ctx, name)
				if err != nil {
					s.logger.Warn("GetOrCreateCategoryByName failed", zap.String("name", name), zap.Error(err))
					continue
				}
				if !seen[id] {
					seen[id] = true
					finalIDs = append(finalIDs, id)
				}
			}
		}
		if len(finalIDs) > 0 {
			if err := s.businessRepo.AddCategories(ctx, businessID, finalIDs); err != nil {
				s.logger.Error("Failed to add business categories", zap.String("business_id", businessID), zap.Error(err))
			}
		}
	}

	s.logger.Info("Business updated", zap.String("business_id", businessID), zap.String("user_id", userID))

	// Drop every cached variant so the GetBusiness call below — and any
	// subsequent read from a different viewer — returns the fresh row.
	s.invalidateBusinessCache(ctx, businessID)

	// Return enriched business
	return s.GetBusiness(ctx, businessID, &userID)
}

// DeleteBusiness soft deletes a business profile
func (s *BusinessService) DeleteBusiness(ctx context.Context, businessID, userID string) error {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return utils.NewUnauthorizedError("You don't have permission to delete this business", nil)
	}

	// Delete business
	if err := s.businessRepo.Delete(ctx, businessID); err != nil {
		s.logger.Error("Failed to delete business", zap.String("business_id", businessID), zap.Error(err))
		return utils.NewInternalError("Failed to delete business", err)
	}

	s.logger.Info("Business deleted", zap.String("business_id", businessID), zap.String("user_id", userID))
	s.invalidateBusinessCache(ctx, businessID)
	return nil
}

// SetBusinessHours sets operating hours for a business
func (s *BusinessService) SetBusinessHours(ctx context.Context, businessID, userID string, req *models.SetBusinessHoursRequest) error {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return utils.NewUnauthorizedError("You don't have permission to update this business", nil)
	}

	// Delete existing hours
	if err := s.businessRepo.DeleteHoursByBusinessID(ctx, businessID); err != nil {
		s.logger.Error("Failed to delete existing hours", zap.String("business_id", businessID), zap.Error(err))
	}

	// Add new hours
	now := time.Now()
	for _, hourReq := range req.Hours {
		hours := &models.BusinessHours{
			ID:                uuid.New().String(),
			BusinessProfileID: businessID,
			Day:               hourReq.Day,
			IsClosed:          hourReq.IsClosed,
			CreatedAt:         now,
			UpdatedAt:         now,
		}

		// Parse time strings if provided and not closed
		if !hourReq.IsClosed {
			if hourReq.OpenTime != "" {
				openTime, err := time.Parse("15:04", hourReq.OpenTime)
				if err == nil {
					hours.OpenTime = &openTime
				}
			}
			if hourReq.CloseTime != "" {
				closeTime, err := time.Parse("15:04", hourReq.CloseTime)
				if err == nil {
					hours.CloseTime = &closeTime
				}
			}
		}

		if err := s.businessRepo.UpsertHours(ctx, hours); err != nil {
			s.logger.Error("Failed to upsert business hours",
				zap.String("business_id", businessID),
				zap.String("day", hourReq.Day),
				zap.Error(err),
			)
			// Continue with other days
		}
	}

	s.logger.Info("Business hours set", zap.String("business_id", businessID))
	return nil
}

// UploadAvatar uploads a business avatar
func (s *BusinessService) UploadAvatar(ctx context.Context, businessID, userID, photoURL string) error {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return utils.NewUnauthorizedError("You don't have permission to update this business", nil)
	}

	// Update avatar
	business.Avatar = &models.Photo{URL: photoURL}
	business.UpdatedAt = time.Now()

	if err := s.businessRepo.Update(ctx, business); err != nil {
		s.logger.Error("Failed to update business avatar", zap.String("business_id", businessID), zap.Error(err))
		return utils.NewInternalError("Failed to update avatar", err)
	}

	// Drop every cached BusinessResponse for this id so subsequent GETs
	// reflect the new avatar URL. Without this the Redis cache keeps the
	// pre-upload record and the mobile profile + dashboard keep rendering
	// the stale avatar even after refresh.
	s.invalidateBusinessCache(ctx, businessID)

	s.logger.Info("Business avatar uploaded", zap.String("business_id", businessID))
	return nil
}

// UploadCover uploads a business cover photo
func (s *BusinessService) UploadCover(ctx context.Context, businessID, userID, photoURL string) error {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return utils.NewUnauthorizedError("You don't have permission to update this business", nil)
	}

	// Update cover
	business.Cover = &models.Photo{URL: photoURL}
	business.UpdatedAt = time.Now()

	if err := s.businessRepo.Update(ctx, business); err != nil {
		s.logger.Error("Failed to update business cover", zap.String("business_id", businessID), zap.Error(err))
		return utils.NewInternalError("Failed to update cover", err)
	}

	// Same cache-invalidation requirement as UploadAvatar — without this
	// the next GET serves the cached pre-upload BusinessResponse.
	s.invalidateBusinessCache(ctx, businessID)

	s.logger.Info("Business cover uploaded", zap.String("business_id", businessID))
	return nil
}

const maxBusinessGalleryImages = 10

// AddGalleryImage adds an image to business gallery (max 10 per business).
func (s *BusinessService) AddGalleryImage(ctx context.Context, businessID, userID, photoURL string) error {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return utils.NewUnauthorizedError("You don't have permission to update this business", nil)
	}

	// Enforce gallery limit
	existing, err := s.businessRepo.GetAttachmentsByBusinessID(ctx, businessID)
	if err != nil {
		return utils.NewInternalError("Failed to get gallery", err)
	}
	if len(existing) >= maxBusinessGalleryImages {
		return utils.NewBadRequestError("Gallery limit reached (max 10 images)", nil)
	}

	// Add attachment
	now := time.Now()
	attachment := &models.BusinessAttachment{
		ID:                uuid.New().String(),
		BusinessProfileID: businessID,
		Photo:             models.Photo{URL: photoURL},
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	if err := s.businessRepo.AddAttachment(ctx, attachment); err != nil {
		s.logger.Error("Failed to add gallery image", zap.String("business_id", businessID), zap.Error(err))
		return utils.NewInternalError("Failed to add gallery image", err)
	}

	s.logger.Info("Gallery image added", zap.String("business_id", businessID))
	return nil
}

// DeleteGalleryImage removes an image from business gallery
func (s *BusinessService) DeleteGalleryImage(ctx context.Context, businessID, userID, attachmentID string) error {
	// Get existing business
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Check ownership
	if business.UserID != userID {
		return utils.NewUnauthorizedError("You don't have permission to update this business", nil)
	}

	// Delete attachment
	if err := s.businessRepo.DeleteAttachment(ctx, businessID, attachmentID); err != nil {
		s.logger.Error("Failed to delete gallery image", zap.String("attachment_id", attachmentID), zap.Error(err))
		return utils.NewInternalError("Failed to delete gallery image", err)
	}

	s.logger.Info("Gallery image deleted", zap.String("attachment_id", attachmentID))
	return nil
}

// FollowBusiness follows a business
func (s *BusinessService) FollowBusiness(ctx context.Context, businessID, userID string) error {
	// Get business to know owner and avoid self-notify
	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return utils.NewNotFoundError("Business not found", err)
	}

	// Follow business
	if err := s.businessRepo.Follow(ctx, businessID, userID); err != nil {
		s.logger.Error("Failed to follow business", zap.String("business_id", businessID), zap.Error(err))
		return utils.NewInternalError("Failed to follow business", err)
	}

	// Notify business owner (skip if follower is the owner)
	if business.UserID != userID {
		bgtasks.Submit(func(ctxDetach context.Context) {
			actor, _ := s.userRepo.GetProfileByUserID(ctxDetach, userID)
			actorName := ""
			actorAvatar := ""
			actorAvatarColor := ""
			if actor != nil {
				if n := actor.FullName(); n != "" {
					actorName = n
				}
				if actor.Avatar != nil && actor.Avatar.URL != "" {
					actorAvatar = actor.Avatar.URL
				}
				if actor.AvatarColor != nil && *actor.AvatarColor != "" {
					actorAvatarColor = *actor.AvatarColor
				}
			}
			title := strings.TrimSpace(actorName + " started following your business")
			// Distinct body so the banner / in-app row doesn't repeat the title.
			msg := "Tap to view their profile"
			data := map[string]interface{}{
				"actor_id":           userID,
				"actor_name":         actorName,
				"actor_avatar":       actorAvatar,
				"actor_avatar_color": actorAvatarColor,
				"business_id":        businessID,
			}
			_, _ = s.notificationService.CreateNotification(ctxDetach, &models.CreateNotificationRequest{
				UserID:  business.UserID,
				Type:    models.NotificationTypeBusinessFollow,
				Title:   &title,
				Message: &msg,
				Data:    data,
			})

			// Growth milestone — celebrate round follower counts. Fires at
			// most once per threshold in practice (the count crosses each
			// value once, barring unfollow/refollow churn).
			if count, cerr := s.businessRepo.GetFollowerCount(ctxDetach, businessID); cerr == nil {
				for _, m := range []int{10, 25, 50, 100, 250, 500, 1000, 5000} {
					if count == m {
						mTitle := fmt.Sprintf("🎉 %s reached %d followers", business.Name, m)
						mMsg := "Keep posting updates to grow your audience."
						_, _ = s.notificationService.CreateNotification(ctxDetach, &models.CreateNotificationRequest{
							UserID:  business.UserID,
							Type:    models.NotificationTypeBusinessMilestone,
							Title:   &mTitle,
							Message: &mMsg,
							Data: map[string]interface{}{
								"type":        string(models.NotificationTypeBusinessMilestone),
								"business_id": businessID,
								"milestone":   m,
							},
						})
						break
					}
				}
			}
		})
	}

	s.logger.Info("Business followed", zap.String("business_id", businessID), zap.String("user_id", userID))
	// Follower count + viewer.is_following changed for every viewer of this
	// business — evict all variants so the next read shows the new state.
	s.invalidateBusinessCache(ctx, businessID)
	return nil
}

// UnfollowBusiness unfollows a business
func (s *BusinessService) UnfollowBusiness(ctx context.Context, businessID, userID string) error {
	// Unfollow business
	if err := s.businessRepo.Unfollow(ctx, businessID, userID); err != nil {
		s.logger.Error("Failed to unfollow business", zap.String("business_id", businessID), zap.Error(err))
		return utils.NewInternalError("Failed to unfollow business", err)
	}

	s.logger.Info("Business unfollowed", zap.String("business_id", businessID), zap.String("user_id", userID))
	s.invalidateBusinessCache(ctx, businessID)
	return nil
}

// ListBusinesses lists business profiles with filters
func (s *BusinessService) ListBusinesses(ctx context.Context, filter *models.BusinessListFilter, viewerID *string) ([]*models.BusinessResponse, error) {
	// Get businesses
	businesses, err := s.businessRepo.List(ctx, filter)
	if err != nil {
		s.logger.Error("Failed to list businesses", zap.Error(err))
		return nil, utils.NewInternalError("Failed to list businesses", err)
	}

	// Enrich businesses
	var enrichedBusinesses []*models.BusinessResponse
	for _, business := range businesses {
		enriched, err := s.enrichBusiness(ctx, business, viewerID)
		if err != nil {
			s.logger.Warn("Failed to enrich business", zap.String("business_id", business.ID), zap.Error(err))
			continue
		}
		enrichedBusinesses = append(enrichedBusinesses, enriched)
	}

	return enrichedBusinesses, nil
}

// GetAllCategories gets all business categories, optionally filtered by search (name).
func (s *BusinessService) GetAllCategories(ctx context.Context, search *string) ([]*models.BusinessCategory, error) {
	categories, err := s.businessRepo.GetAllCategories(ctx, search)
	if err != nil {
		s.logger.Error("Failed to get business categories", zap.Error(err))
		return nil, utils.NewInternalError("Failed to get categories", err)
	}
	if categories == nil {
		categories = []*models.BusinessCategory{}
	}
	return categories, nil
}

// GetBusinessHours returns operating hours for a business (public, no auth required).
func (s *BusinessService) GetBusinessHours(ctx context.Context, businessID string) ([]models.BusinessHoursResponse, error) {
	hours, err := s.businessRepo.GetHoursByBusinessID(ctx, businessID)
	if err != nil {
		s.logger.Error("Failed to get business hours", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get hours", err)
	}
	if len(hours) == 0 {
		return []models.BusinessHoursResponse{}, nil
	}
	out := make([]models.BusinessHoursResponse, 0, len(hours))
	for _, h := range hours {
		hourResp := models.BusinessHoursResponse{
			Day:      h.Day,
			IsClosed: h.IsClosed,
		}
		if h.OpenTime != nil {
			timeStr := fmt.Sprintf("%02d:%02d", h.OpenTime.Hour(), h.OpenTime.Minute())
			hourResp.OpenTime = &timeStr
		}
		if h.CloseTime != nil {
			timeStr := fmt.Sprintf("%02d:%02d", h.CloseTime.Hour(), h.CloseTime.Minute())
			hourResp.CloseTime = &timeStr
		}
		out = append(out, hourResp)
	}
	return out, nil
}

// GetBusinessGallery returns all gallery attachments for a business (separate from profile).
func (s *BusinessService) GetBusinessGallery(ctx context.Context, businessID string) ([]*models.GalleryItem, error) {
	attachments, err := s.businessRepo.GetAttachmentsByBusinessID(ctx, businessID)
	if err != nil {
		s.logger.Error("Failed to get business gallery", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get gallery", err)
	}
	if len(attachments) == 0 {
		return []*models.GalleryItem{}, nil
	}
	out := make([]*models.GalleryItem, len(attachments))
	for i, att := range attachments {
		out[i] = &models.GalleryItem{ID: att.ID, Photo: att.Photo}
	}
	return out, nil
}

// defaultAvatarColorForBusiness returns a deterministic hex color for businessID when DB has no avatar_color (e.g. old rows).
var defaultBusinessAvatarColors = []string{
	"#7C6274", "#6B8E9F", "#8B9A6B", "#9B7B8E", "#6A8B7C", "#8B756B", "#7B8B9E", "#9A7B6C",
}

func defaultAvatarColorForBusiness(businessID string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(businessID)) // fnv.Hash.Write is documented never to error
	return defaultBusinessAvatarColors[int(h.Sum32())%len(defaultBusinessAvatarColors)]
}

// GetBusinessInsights returns the owner-only analytics payload: per-day
// views / new-followers / new-reviews series for the trailing `days` window
// plus all-time totals. Non-owners get an authorization error.
func (s *BusinessService) GetBusinessInsights(ctx context.Context, businessID, userID string, days int) (*models.BusinessInsightsResponse, error) {
	if days < 1 {
		days = 28
	}
	if days > 365 {
		days = 365
	}

	business, err := s.businessRepo.GetByID(ctx, businessID)
	if err != nil {
		return nil, utils.NewNotFoundError("Business not found", err)
	}
	if business.UserID != userID {
		return nil, utils.NewUnauthorizedError("You don't have permission to view this business's insights", nil)
	}

	views, err := s.businessRepo.GetDailyViews(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily views", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	followers, err := s.businessRepo.GetDailyNewFollowers(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily followers", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	reviews, err := s.businessRepo.GetDailyNewReviews(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily reviews", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	likes, err := s.businessRepo.GetDailyPostLikes(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily post likes", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	comments, err := s.businessRepo.GetDailyPostComments(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily post comments", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	postViews, err := s.businessRepo.GetDailyPostViews(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily post views", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	distribution, err := s.businessRepo.GetRatingDistribution(ctx, businessID)
	if err != nil {
		s.logger.Error("Failed to get rating distribution", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	postCounts, err := s.businessRepo.GetOwnerPostCounts(ctx, businessID, userID)
	if err != nil {
		s.logger.Error("Failed to get owner post counts", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	sold, err := s.businessRepo.GetDailySoldItems(ctx, userID, days)
	if err != nil {
		s.logger.Error("Failed to get daily sold items", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	eventRSVPs, err := s.businessRepo.GetDailyEventRSVPs(ctx, businessID, days)
	if err != nil {
		s.logger.Error("Failed to get daily event RSVPs", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	attendees, err := s.businessRepo.GetEventAttendeeTotal(ctx, businessID)
	if err != nil {
		s.logger.Error("Failed to get event attendee total", zap.String("business_id", businessID), zap.Error(err))
		return nil, utils.NewInternalError("Failed to get insights", err)
	}
	// JSON object keys are strings; convert star ints for the payload.
	dist := make(map[string]int, len(distribution))
	for star, count := range distribution {
		dist[strconv.Itoa(star)] = count
	}

	return &models.BusinessInsightsResponse{
		Days:                days,
		Views:               views,
		Followers:           followers,
		Reviews:             reviews,
		Likes:               likes,
		Comments:            comments,
		PostViews:           postViews,
		Sold:                sold,
		EventRSVPs:          eventRSVPs,
		RatingDistribution:  dist,
		AvgRating:           business.AvgRating,
		TotalViews:          business.TotalViews,
		TotalFollowers:      business.TotalFollow,
		TotalReviews:        business.ReviewCount,
		TotalEventAttendees: attendees,
		PostCounts:          postCounts,
	}, nil
}

// enrichBusiness enriches a business with categories, hours, and following status (gallery is separate endpoint).
func (s *BusinessService) enrichBusiness(ctx context.Context, business *models.BusinessProfile, viewerID *string) (*models.BusinessResponse, error) {
	avatarColor := business.AvatarColor
	if avatarColor == nil || *avatarColor == "" {
		c := defaultAvatarColorForBusiness(business.ID)
		avatarColor = &c
	}
	response := &models.BusinessResponse{
		ID:             business.ID,
		UserID:         business.UserID,
		Name:           business.Name,
		LicenseNo:      business.LicenseNo,
		Description:    business.Description,
		Address:        business.Address,
		PhoneNumber:    business.PhoneNumber,
		Email:          business.Email,
		Website:        business.Website,
		Avatar:         business.Avatar,
		AvatarColor:    avatarColor,
		Cover:          business.Cover,
		Status:         business.Status,
		AdditionalInfo: business.AdditionalInfo,
		Province:       business.Province,
		District:       business.District,
		Neighborhood:   business.Neighborhood,
		ShowLocation:   business.ShowLocation,
		TotalViews:     business.TotalViews,
		TotalFollow:    business.TotalFollow,
		IsVerified:     business.IsVerified,
		CreatedAt:      business.CreatedAt,
		UpdatedAt:      business.UpdatedAt,
	}

	// Add location info
	if business.AddressLocation != nil && business.AddressLocation.Valid {
		lat, lng := business.AddressLocation.P.Y, business.AddressLocation.P.X
		response.Location = &models.LocationInfo{
			Latitude:     &lat,
			Longitude:    &lng,
			Country:      business.Country,
			Province:     business.Province,
			District:     business.District,
			Neighborhood: business.Neighborhood,
		}
		// address_location as "(x,y)" for mobile: app uses x=latitude, y=longitude
		addrLoc := fmt.Sprintf("(%.6f,%.6f)", lat, lng)
		response.AddressLocation = &addrLoc
	}
	response.Country = business.Country

	// Fan out the three independent DB lookups (categories, hours,
	// is_following) so the enrichment takes ~max(3 queries) instead of
	// ~sum(3 queries). Each goroutine writes to its own field of the
	// response — no shared mutable state, no mutex needed. Errors are
	// individually logged but never fail the request (same semantics as
	// the previous serial version).
	var wg sync.WaitGroup

	response.Categories = []models.BusinessCategory{} // never nil even on error

	wg.Add(1)
	go func() {
		defer wg.Done()
		categories, err := s.businessRepo.GetCategoriesByBusinessID(ctx, business.ID)
		if err != nil {
			s.logger.Warn("enrichBusiness: categories fetch failed",
				zap.String("business_id", business.ID), zap.Error(err))
			return
		}
		if len(categories) == 0 {
			return
		}
		out := make([]models.BusinessCategory, len(categories))
		for i, cat := range categories {
			out[i] = *cat
		}
		response.Categories = out
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		hours, err := s.businessRepo.GetHoursByBusinessID(ctx, business.ID)
		if err != nil {
			s.logger.Warn("enrichBusiness: hours fetch failed",
				zap.String("business_id", business.ID), zap.Error(err))
			return
		}
		if len(hours) == 0 {
			return
		}
		hoursResponse := make([]models.BusinessHoursResponse, 0, len(hours))
		for _, h := range hours {
			hourResp := models.BusinessHoursResponse{
				Day:      h.Day,
				IsClosed: h.IsClosed,
			}
			if h.OpenTime != nil {
				timeStr := fmt.Sprintf("%02d:%02d", h.OpenTime.Hour(), h.OpenTime.Minute())
				hourResp.OpenTime = &timeStr
			}
			if h.CloseTime != nil {
				timeStr := fmt.Sprintf("%02d:%02d", h.CloseTime.Hour(), h.CloseTime.Minute())
				hourResp.CloseTime = &timeStr
			}
			hoursResponse = append(hoursResponse, hourResp)
		}
		response.Hours = hoursResponse
	}()

	// Skip the IsFollowing query when the viewer is anonymous — saves an
	// entire roundtrip on every unauthenticated business view.
	if viewerID != nil && *viewerID != "" {
		viewer := *viewerID
		wg.Add(1)
		go func() {
			defer wg.Done()
			isFollowing, err := s.businessRepo.IsFollowing(ctx, business.ID, viewer)
			if err != nil {
				s.logger.Warn("enrichBusiness: is_following fetch failed",
					zap.String("business_id", business.ID), zap.Error(err))
				return
			}
			response.IsFollowing = isFollowing
		}()
	}

	wg.Wait()

	// Anonymous callers must not scrape contact PII or exact pins — the
	// mobile app masks these in the UI, but this is the real boundary.
	// Coordinates round to 2 decimals (~1 km) so guest map browsing still
	// places the business in the right area.
	if viewerID == nil || *viewerID == "" {
		response.Email = nil
		response.PhoneNumber = nil
		if response.Location != nil && response.Location.Latitude != nil && response.Location.Longitude != nil {
			lat := math.Round(*response.Location.Latitude*100) / 100
			lng := math.Round(*response.Location.Longitude*100) / 100
			response.Location.Latitude = &lat
			response.Location.Longitude = &lng
			addrLoc := fmt.Sprintf("(%.2f,%.2f)", lat, lng)
			response.AddressLocation = &addrLoc
		}
	}

	return response, nil
}

// stringPtr returns nil for empty s, otherwise a pointer to s.
func stringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
