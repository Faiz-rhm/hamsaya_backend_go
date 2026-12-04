package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hamsaya/backend/internal/mocks"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/testutil"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// newTestPostService builds a PostService wiring in only the repos the caller
// supplies; every other slot gets a fresh zero-value mock so the constructor
// does not panic.
func newTestPostService(
	postRepo *mocks.MockPostRepository,
	userRepo *mocks.MockUserRepository,
) *PostService {
	return NewPostService(
		postRepo,
		new(mocks.MockPollRepository),
		userRepo,
		new(mocks.MockBusinessRepository),
		new(mocks.MockRelationshipsRepository),
		new(mocks.MockCategoryRepository),
		new(mocks.MockEventRepository),
		nil, // notificationService
		nil, // fanoutService
		new(mocks.MockFanoutRepository),
		nil, // dailyLimitService — tests bypass the gate (see CreatePost: nil-check)
		nil, // automodService — tests bypass the scan (see CreatePost: nil-check)
		"hamsaya-uploads",
		zap.NewNop(),
	)
}

func TestUpdatePostPickupLocation(t *testing.T) {
	t.Setenv("DISABLE_REVERSE_GEOCODE", "1")
	for _, tc := range []struct {
		name                   string
		latitude               float64
		district, wantDistrict *string
		wantNeighborhood       *string
	}{
		{"same point retains its address", 34.53, nil, stringPtr("Kabul"), stringPtr("Shahr-e Naw")},
		{"new point clears its old address", 34.35, nil, nil, nil},
		{"new point saves its own address", 34.35, stringPtr("Chahar Asiab"), stringPtr("Chahar Asiab"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			longitude := 69.17
			postRepo := new(mocks.MockPostRepository)
			userRepo := new(mocks.MockUserRepository)
			svc := newTestPostService(postRepo, userRepo)
			post := testutil.CreateTestPost("post-1", "owner-1", models.PostTypeSell)
			post.AddressLocation = &pgtype.Point{P: pgtype.Vec2{X: longitude, Y: 34.53}, Valid: true}
			post.District = stringPtr("Kabul")
			post.Neighborhood = stringPtr("Shahr-e Naw")

			postRepo.On("GetByID", mock.Anything, post.ID).Return(post, nil)
			postRepo.On("Update", mock.Anything, mock.MatchedBy(func(updated *models.Post) bool {
				return updated.AddressLocation.P == (pgtype.Vec2{X: longitude, Y: tc.latitude}) &&
					assert.ObjectsAreEqual(tc.wantDistrict, updated.District) &&
					assert.ObjectsAreEqual(tc.wantNeighborhood, updated.Neighborhood)
			})).Return(nil).Once()
			postRepo.On("GetAttachmentsByPostID", mock.Anything, post.ID).Return(nil, nil)
			postRepo.On("GetEngagementStatus", mock.Anything, "owner-1", post.ID).Return(false, false, nil)
			userRepo.On("GetProfileByUserID", mock.Anything, "owner-1").Return(nil, errors.New("profile missing"))

			result, err := svc.UpdatePost(context.Background(), post.ID, "owner-1", &models.UpdatePostRequest{
				Latitude: &tc.latitude, Longitude: &longitude, District: tc.district,
			})
			require.NoError(t, err)
			require.NotNil(t, result.Location)
			assert.Equal(t, tc.latitude, *result.Location.Latitude)
			postRepo.AssertExpectations(t)
		})
	}
}

// ─── DeletePost ──────────────────────────────────────────────────────────────

func TestPostService_DeletePost(t *testing.T) {
	t.Run("post not found", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(nil, errors.New("not found"))

		err := svc.DeletePost(context.Background(), "post-1", "user-1")

		assert.Error(t, err)
		assert.Contains(t, strings.ToLower(err.Error()), "not found")
		postRepo.AssertExpectations(t)
	})

	t.Run("not owner", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		ownerID := "owner-user"
		post := testutil.CreateTestPost("post-1", ownerID, models.PostTypeFeed)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(post, nil)

		err := svc.DeletePost(context.Background(), "post-1", "other-user")

		assert.Error(t, err)
		assert.Contains(t, strings.ToLower(err.Error()), "permission")
		postRepo.AssertExpectations(t)
	})

	t.Run("success", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		userID := "user-1"
		post := testutil.CreateTestPost("post-1", userID, models.PostTypeFeed)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(post, nil)
		postRepo.On("Delete", mock.Anything, "post-1").
			Return(nil)

		err := svc.DeletePost(context.Background(), "post-1", userID)

		assert.NoError(t, err)
		postRepo.AssertExpectations(t)
	})
}

// ─── LikePost ────────────────────────────────────────────────────────────────

func TestPostService_LikePost(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		userID := "user-1"
		post := testutil.CreateTestPost("post-1", userID, models.PostTypeFeed)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(post, nil)
		postRepo.On("LikePost", mock.Anything, userID, "post-1").
			Return(nil)

		err := svc.LikePost(context.Background(), userID, "post-1")

		assert.NoError(t, err)
		postRepo.AssertExpectations(t)
	})

	t.Run("failure", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		userID := "user-1"
		post := testutil.CreateTestPost("post-1", userID, models.PostTypeFeed)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(post, nil)
		postRepo.On("LikePost", mock.Anything, userID, "post-1").
			Return(errors.New("db error"))

		err := svc.LikePost(context.Background(), userID, "post-1")

		assert.Error(t, err)
		postRepo.AssertExpectations(t)
	})
}

// ─── UnlikePost ──────────────────────────────────────────────────────────────

func TestPostService_UnlikePost(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		userID := "user-1"

		postRepo.On("UnlikePost", mock.Anything, userID, "post-1").
			Return(nil)

		err := svc.UnlikePost(context.Background(), userID, "post-1")

		assert.NoError(t, err)
		postRepo.AssertExpectations(t)
	})
}

// ─── BookmarkPost ─────────────────────────────────────────────────────────────

func TestPostService_BookmarkPost(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		userID := "user-1"
		post := testutil.CreateTestPost("post-1", userID, models.PostTypeFeed)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(post, nil)
		postRepo.On("BookmarkPost", mock.Anything, userID, "post-1").
			Return(nil)

		err := svc.BookmarkPost(context.Background(), userID, "post-1")

		assert.NoError(t, err)
		postRepo.AssertExpectations(t)
	})
}

// ─── UnbookmarkPost ───────────────────────────────────────────────────────────

func TestPostService_UnbookmarkPost(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		userID := "user-1"

		postRepo.On("UnbookmarkPost", mock.Anything, userID, "post-1").
			Return(nil)

		err := svc.UnbookmarkPost(context.Background(), userID, "post-1")

		assert.NoError(t, err)
		postRepo.AssertExpectations(t)
	})
}

// ─── GetPost ──────────────────────────────────────────────────────────────────

func TestPostService_GetPost(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(nil, errors.New("not found"))

		result, err := svc.GetPost(context.Background(), "post-1", nil)

		assert.Error(t, err)
		assert.Nil(t, result)
		assert.Contains(t, strings.ToLower(err.Error()), "not found")
		postRepo.AssertExpectations(t)
	})

	t.Run("success", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)

		viewerID := "viewer-1"
		ownerID := "owner-1"
		post := testutil.CreateTestPost("post-1", ownerID, models.PostTypeFeed)
		profile := testutil.CreateTestProfile("profile-1", "John", "Doe")

		postRepo.On("GetByID", mock.Anything, "post-1").
			Return(post, nil)
		// enrichPost calls GetProfileByUserID for the author
		userRepo.On("GetProfileByUserID", mock.Anything, ownerID).
			Return(profile, nil)
		// GetAttachmentsByPostID is always called during enrichment
		postRepo.On("GetAttachmentsByPostID", mock.Anything, "post-1").
			Return(nil, errors.New("no attachments"))
		// GetEngagementStatus is called when viewerID is set
		postRepo.On("GetEngagementStatus", mock.Anything, viewerID, "post-1").
			Return(false, false, nil)

		result, err := svc.GetPost(context.Background(), "post-1", &viewerID)

		assert.NoError(t, err)
		assert.NotNil(t, result)
		assert.Equal(t, "post-1", result.ID)
		postRepo.AssertExpectations(t)
		userRepo.AssertExpectations(t)
	})

	t.Run("seller phone and country code require sign-in", func(t *testing.T) {
		postRepo := new(mocks.MockPostRepository)
		userRepo := new(mocks.MockUserRepository)
		svc := newTestPostService(postRepo, userRepo)
		viewerID, ownerID := "viewer-1", "owner-1"
		phone, countryCode := "2125550100", "+1"
		post := testutil.CreateTestPost("sale-1", ownerID, models.PostTypeSell)
		post.ContactNo, post.CountryCode = &phone, &countryCode
		postRepo.On("GetByID", mock.Anything, post.ID).Return(post, nil)
		postRepo.On("GetAttachmentsByPostID", mock.Anything, post.ID).Return(nil, nil)
		postRepo.On("GetEngagementStatus", mock.Anything, viewerID, post.ID).Return(false, false, nil)
		userRepo.On("GetProfileByUserID", mock.Anything, ownerID).
			Return(testutil.CreateTestProfile("profile-1", "John", "Doe"), nil)

		sale, err := svc.GetPost(context.Background(), post.ID, &viewerID)
		if assert.NoError(t, err) && assert.NotNil(t, sale) {
			assert.Equal(t, &phone, sale.ContactNo)
			assert.Equal(t, &countryCode, sale.CountryCode)
		}

		publicSale, err := svc.GetPost(context.Background(), post.ID, nil)
		if assert.NoError(t, err) && assert.NotNil(t, publicSale) {
			assert.Nil(t, publicSale.ContactNo)
			assert.Nil(t, publicSale.CountryCode)
		}
	})
}

func TestRestrictedPostAudienceRejectsGuestsAndUnauthorizedViewers(t *testing.T) {
	ctx := context.Background()
	post := testutil.CreateTestPost("restricted", "owner", models.PostTypeFeed)
	post.Visibility = models.VisibilityPrivate
	repo := new(mocks.MockPostRepository)
	repo.On("GetByID", mock.Anything, post.ID).Return(post, nil)
	repo.On("CanViewAudience", mock.Anything, post.ID, "outsider").Return(false, nil).Once()
	svc := newTestPostService(repo, new(mocks.MockUserRepository))

	result, err := svc.GetPost(ctx, post.ID, nil)
	require.Error(t, err)
	require.Nil(t, result)
	result, err = svc.GetPost(ctx, post.ID, stringPtr("outsider"))
	require.Error(t, err)
	require.Nil(t, result)
	repo.AssertExpectations(t)
}
