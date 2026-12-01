package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/internal/mocks"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/services"
	"github.com/hamsaya/backend/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	profileTestUserID   = "profile-test-user-001"
	profileTestTargetID = "profile-test-target-002"
)

func newProfileRouter(
	t *testing.T,
	userRepo *mocks.MockUserRepository,
	postRepo *mocks.MockPostRepository,
	relRepo *mocks.MockRelationshipsRepository,
) *gin.Engine {
	t.Helper()
	commentRepo := &mocks.MockCommentRepository{}
	svc := services.NewProfileService(userRepo, postRepo, commentRepo, relRepo, zap.NewNop())
	h := NewProfileHandler(svc, nil, nil, testutil.CreateTestValidator(), zap.NewNop())

	authed := authContextMiddleware(profileTestUserID, "profile-sess-001")
	r := gin.New()

	r.GET("/api/v1/users/me", authed, h.GetMyProfile)
	r.PUT("/api/v1/users/me", authed, h.UpdateProfile)
	r.DELETE("/api/v1/users/me", authed, h.DeleteAccount)
	r.GET("/api/v1/users/:user_id", authed, h.GetUserProfile)

	// Unauthed routes for testing missing user_id
	r.GET("/api/v1/noauth/me", h.GetMyProfile)
	r.PUT("/api/v1/noauth/me", h.UpdateProfile)

	return r
}

func TestProfileHandler_DeleteAccount(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		status int
	}{
		{"mobile request without a body", "", http.StatusOK},
		{"web request with reason", `{"reason":"Personal reason","details":"Switching accounts"}`, http.StatusOK},
		{"invalid JSON", "{", http.StatusBadRequest},
		{"reason is too long", fmt.Sprintf(`{"reason":%q}`, strings.Repeat("a", 121)), http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			users := &mocks.MockUserRepository{}
			if tc.status == http.StatusOK {
				users.On("SoftDelete", mock.Anything, profileTestUserID).Return(nil).Once()
				users.On("RevokeAllUserSessions", mock.Anything, profileTestUserID).Return(nil).Once()
			}
			router := newProfileRouter(t, users, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodDelete, "/api/v1/users/me", strings.NewReader(tc.body))
			router.ServeHTTP(w, req)
			assert.Equal(t, tc.status, w.Code)
			users.AssertExpectations(t)
		})
	}
}

// --- GetMyProfile ---

func TestProfileHandler_GetMyProfile(t *testing.T) {
	t.Run("no user_id in context", func(t *testing.T) {
		r := newProfileRouter(t, &mocks.MockUserRepository{}, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/v1/noauth/me", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("user not found — not active or deleted", func(t *testing.T) {
		userRepo := &mocks.MockUserRepository{}
		userRepo.On("GetByID", mock.Anything, profileTestUserID).
			Return(nil, fmt.Errorf("not found"))
		userRepo.On("GetByIDIncludingDeleted", mock.Anything, profileTestUserID).
			Return(nil, fmt.Errorf("not found"))
		r := newProfileRouter(t, userRepo, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		userRepo.AssertExpectations(t)
	})

	t.Run("profile fetch error", func(t *testing.T) {
		userRepo := &mocks.MockUserRepository{}
		user := testutil.CreateTestUser(profileTestUserID, "me@example.com")
		userRepo.On("GetByID", mock.Anything, profileTestUserID).Return(user, nil)
		userRepo.On("GetProfileByUserID", mock.Anything, profileTestUserID).
			Return(nil, fmt.Errorf("db error"))
		r := newProfileRouter(t, userRepo, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		userRepo.AssertExpectations(t)
	})
}

func TestProfileHandler_OwnerCompletion(t *testing.T) {
	userRepo := new(mocks.MockUserRepository)
	postRepo := new(mocks.MockPostRepository)
	relationships := new(mocks.MockRelationshipsRepository)
	user := testutil.CreateTestUser(profileTestUserID, "owner@example.com")
	profile := testutil.CreateTestProfile(profileTestUserID, "Test", "Owner")
	profile.Avatar = &models.Photo{URL: "https://example.com/avatar.webp"}
	userRepo.On("GetByID", mock.Anything, profileTestUserID).Return(user, nil)
	userRepo.On("GetProfileByUserID", mock.Anything, profileTestUserID).Return(profile, nil)
	userRepo.On("UpdateProfile", mock.Anything, profile).Return(nil).Once()
	postRepo.On("CountPostsByUser", mock.Anything, profileTestUserID).Return(0, nil)
	relationships.On("GetFollowersCount", mock.Anything, profileTestUserID).Return(0, nil)
	relationships.On("GetFollowingCount", mock.Anything, profileTestUserID).Return(0, nil)
	router := newProfileRouter(t, userRepo, postRepo, relationships)

	read := httptest.NewRecorder()
	router.ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil))
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	var initial models.FullProfileResponse
	require.NoError(t, json.Unmarshal(read.Body.Bytes(), &initial))
	assert.Equal(t, 37, initial.CompletionPercent)
	assert.ElementsMatch(t, []string{"about", "gender", "province", "district", "location"}, initial.MissingFields)
	assert.Equal(t, user.Email, initial.Email)

	updated := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/users/me", strings.NewReader(`{"about":"Hi, neighbors"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(updated, req)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	var result struct {
		Data models.FullProfileResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &result))
	assert.Equal(t, 50, result.Data.CompletionPercent)
	assert.NotContains(t, result.Data.MissingFields, "about")
	userRepo.AssertExpectations(t)
}

// --- GetUserProfile ---

func TestProfileHandler_GetUserProfile(t *testing.T) {
	t.Run("target user not found", func(t *testing.T) {
		userRepo := &mocks.MockUserRepository{}
		userRepo.On("GetByID", mock.Anything, profileTestTargetID).
			Return(nil, fmt.Errorf("not found"))
		userRepo.On("GetByIDIncludingDeleted", mock.Anything, profileTestTargetID).
			Return(nil, fmt.Errorf("not found"))
		r := newProfileRouter(t, userRepo, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/v1/users/"+profileTestTargetID, nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		userRepo.AssertExpectations(t)
	})

	t.Run("deactivated user returns minimal profile", func(t *testing.T) {
		userRepo := &mocks.MockUserRepository{}
		postRepo := &mocks.MockPostRepository{}

		// GetByID fails, GetByIDIncludingDeleted returns deleted user
		deletedUser := testutil.CreateTestUser(profileTestTargetID, "deleted@example.com")
		now := deletedUser.CreatedAt
		deletedUser.DeletedAt = &now

		userRepo.On("GetByID", mock.Anything, profileTestTargetID).
			Return(nil, fmt.Errorf("not found"))
		userRepo.On("GetByIDIncludingDeleted", mock.Anything, profileTestTargetID).
			Return(deletedUser, nil)
		postRepo.On("CountPostsByUser", mock.Anything, profileTestTargetID).Return(0, nil)

		r := newProfileRouter(t, userRepo, postRepo, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/v1/users/"+profileTestTargetID, nil)
		r.ServeHTTP(w, req)

		// Deactivated profile is returned, no 5xx
		assert.Less(t, w.Code, 500)
		userRepo.AssertExpectations(t)
		postRepo.AssertExpectations(t)
	})
}

// --- UpdateProfile ---

func TestProfileHandler_UpdateProfile(t *testing.T) {
	t.Run("no user_id in context", func(t *testing.T) {
		r := newProfileRouter(t, &mocks.MockUserRepository{}, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPut, "/api/v1/noauth/me",
			strings.NewReader(`{"first_name":"John"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("invalid JSON", func(t *testing.T) {
		r := newProfileRouter(t, &mocks.MockUserRepository{}, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPut, "/api/v1/users/me",
			strings.NewReader(`not-json`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("profile not found in DB", func(t *testing.T) {
		userRepo := &mocks.MockUserRepository{}
		userRepo.On("GetProfileByUserID", mock.Anything, profileTestUserID).
			Return(nil, fmt.Errorf("not found"))
		r := newProfileRouter(t, userRepo, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPut, "/api/v1/users/me",
			strings.NewReader(`{"first_name":"John"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		userRepo.AssertExpectations(t)
	})

	t.Run("update repo error", func(t *testing.T) {
		userRepo := &mocks.MockUserRepository{}
		profile := testutil.CreateTestProfile("prof-1", "John", "Doe")
		userRepo.On("GetProfileByUserID", mock.Anything, profileTestUserID).Return(profile, nil)
		userRepo.On("UpdateProfile", mock.Anything, mock.AnythingOfType("*models.Profile")).
			Return(fmt.Errorf("db error"))
		r := newProfileRouter(t, userRepo, &mocks.MockPostRepository{}, &mocks.MockRelationshipsRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPut, "/api/v1/users/me",
			strings.NewReader(`{"first_name":"Jane"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		userRepo.AssertExpectations(t)
	})
}
