package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	postTestUserID = "post-test-user-001"
	postTestPostID = "post-test-post-001"
)

// buildPostService creates a PostService backed by mock repositories.
// notificationService is nil — PostService nil-guards all calls to it.
func buildPostService(
	postRepo *mocks.MockPostRepository,
	pollRepo *mocks.MockPollRepository,
	userRepo *mocks.MockUserRepository,
	businessRepo *mocks.MockBusinessRepository,
	relRepo *mocks.MockRelationshipsRepository,
	catRepo *mocks.MockCategoryRepository,
	eventRepo *mocks.MockEventRepository,
	fanoutRepo *mocks.MockFanoutRepository,
) *services.PostService {
	fanoutSvc := services.NewFanoutService(fanoutRepo, zap.NewNop())
	return services.NewPostService(
		postRepo, pollRepo, userRepo, businessRepo,
		relRepo, catRepo, eventRepo,
		nil, // notificationService — nil-guarded inside service
		fanoutSvc,
		fanoutRepo,
		nil, // dailyLimitService — tests bypass the gate (nil-checked inside CreatePost)
		nil, // automodService — tests bypass the scan (nil-checked inside CreatePost)
		"hamsaya-uploads",
		zap.NewNop(),
	)
}

// newPostRouter registers PostHandler routes the same way main.go does.
func newPostRouter(
	t *testing.T,
	postRepo *mocks.MockPostRepository,
	pollRepo *mocks.MockPollRepository,
	userRepo *mocks.MockUserRepository,
	businessRepo *mocks.MockBusinessRepository,
	relRepo *mocks.MockRelationshipsRepository,
	catRepo *mocks.MockCategoryRepository,
	eventRepo *mocks.MockEventRepository,
	fanoutRepo *mocks.MockFanoutRepository,
) *gin.Engine {
	t.Helper()
	svc := buildPostService(postRepo, pollRepo, userRepo, businessRepo, relRepo, catRepo, eventRepo, fanoutRepo)
	h := NewPostHandler(svc, nil, testutil.CreateTestValidator(), zap.NewNop())

	authed := authContextMiddleware(postTestUserID, "post-sess-001")
	r := gin.New()
	posts := r.Group("/api/v1/posts", authed)
	posts.GET("", h.GetFeed)
	posts.GET("/feed", h.GetPersonalizedFeed)
	posts.GET("/slug/:slug", h.GetPostByPublicSlug)
	posts.POST("", h.CreatePost)
	posts.GET("/:post_id", h.GetPost)
	posts.PUT("/:post_id", h.UpdatePost)
	posts.DELETE("/:post_id", h.DeletePost)
	posts.POST("/:post_id/like", h.LikePost)
	posts.DELETE("/:post_id/like", h.UnlikePost)
	posts.POST("/:post_id/bookmark", h.BookmarkPost)
	posts.DELETE("/:post_id/bookmark", h.UnbookmarkPost)
	posts.POST("/:post_id/share", h.SharePost)

	// unauthed route for testing missing user_id
	r.POST("/api/v1/posts-noauth", h.CreatePost)

	return r
}

func newMinimalPostRouter(t *testing.T, postRepo *mocks.MockPostRepository) *gin.Engine {
	t.Helper()
	return newPostRouter(t, postRepo,
		&mocks.MockPollRepository{},
		&mocks.MockUserRepository{},
		&mocks.MockBusinessRepository{},
		&mocks.MockRelationshipsRepository{},
		&mocks.MockCategoryRepository{},
		&mocks.MockEventRepository{},
		&mocks.MockFanoutRepository{},
	)
}

func TestPostHandler_GetFeedNearbyCursor(t *testing.T) {
	postRepo := &mocks.MockPostRepository{}
	postRepo.On("CountFeed", mock.Anything, mock.Anything).Return(int64(2), nil).Twice()
	for offset, id := range []string{"nearest", "next-nearest"} {
		postRepo.On("GetFeed", mock.Anything, mock.MatchedBy(func(filter *models.FeedFilter) bool {
			return filter.SortBy == "nearby" && filter.Offset == offset && filter.Cursor == nil
		})).Return([]*models.Post{{ID: id, Type: models.PostTypeSell}}, nil).Once()
		postRepo.On("GetAttachmentsByPostIDs", mock.Anything, []string{id}).Return(nil, nil).Once()
		postRepo.On("GetEngagementStatusBatch", mock.Anything, postTestUserID, []string{id}).
			Return(nil, nil, nil).Once()
	}
	router := newMinimalPostRouter(t, postRepo)
	path := "/api/v1/posts?type=SELL&sort_by=nearby&limit=1&latitude=34.55&longitude=69.16&radius_km=10"
	cursor := ""
	for page, id := range []string{"nearest", "next-nearest"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"&cursor="+cursor, nil))
		require.Equal(t, http.StatusOK, w.Code)
		var response struct {
			Data []models.PostResponse `json:"data"`
			Meta struct {
				CurrentPage int               `json:"currentPage"`
				Sorts       map[string]string `json:"sorts"`
			} `json:"meta"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		require.Len(t, response.Data, 1)
		assert.Equal(t, id, response.Data[0].ID)
		assert.Equal(t, page+1, response.Meta.CurrentPage)
		cursor = response.Meta.Sorts["next_cursor"]
		assert.Equal(t, fmt.Sprint(page+1), cursor)
	}
	postRepo.AssertExpectations(t)
}

func TestPostHandler_GetFeedRecentCursorBreaksTimestampTies(t *testing.T) {
	stamp := time.Date(2026, 12, 8, 4, 30, 37, 310454000, time.UTC)
	ids := []string{"00112233-4455-6677-8899-aabbccddeeff", "00112233-4455-6677-8899-aabbccddee00"}
	postRepo := &mocks.MockPostRepository{}
	postRepo.On("CountFeed", mock.Anything, mock.Anything).Return(int64(2), nil).Twice()
	for i, id := range ids {
		postRepo.On("GetFeed", mock.Anything, mock.MatchedBy(func(filter *models.FeedFilter) bool {
			if i == 0 {
				return filter.Cursor == nil && filter.CursorID == ""
			}
			return filter.Cursor != nil && filter.Cursor.Equal(stamp) && filter.CursorID == ids[0]
		})).Return([]*models.Post{{ID: id, Type: models.PostTypeSell, CreatedAt: stamp}}, nil).Once()
		postRepo.On("GetAttachmentsByPostIDs", mock.Anything, []string{id}).Return(nil, nil).Once()
		postRepo.On("GetEngagementStatusBatch", mock.Anything, postTestUserID, []string{id}).Return(nil, nil, nil).Once()
	}
	router := newMinimalPostRouter(t, postRepo)
	cursor := ""
	for _, id := range ids {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/posts?type=SELL&limit=1", nil)
		query := req.URL.Query()
		query.Set("cursor", cursor)
		req.URL.RawQuery = query.Encode()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var response struct {
			Data []models.PostResponse `json:"data"`
			Meta struct {
				Sorts map[string]string `json:"sorts"`
			} `json:"meta"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		require.Len(t, response.Data, 1)
		require.Equal(t, id, response.Data[0].ID)
		cursor = response.Meta.Sorts["next_cursor"]
		require.Equal(t, stamp.Format(time.RFC3339Nano)+"|"+id, cursor)
	}
	postRepo.AssertExpectations(t)
}

// --- CreatePost ---

func TestPostHandler_CreatePost(t *testing.T) {
	t.Run("no user_id in context", func(t *testing.T) {
		r := newMinimalPostRouter(t, &mocks.MockPostRepository{})

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts-noauth",
			strings.NewReader(`{"type":"FEED","description":"hi"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	tests := []struct {
		name       string
		body       string
		setupMocks func(*mocks.MockPostRepository)
		wantCode   int
	}{
		{
			name:       "invalid JSON",
			body:       `not-json`,
			setupMocks: func(r *mocks.MockPostRepository) {},
			wantCode:   http.StatusBadRequest,
		},
		{
			name:       "missing type field",
			body:       `{"description":"hello"}`,
			setupMocks: func(r *mocks.MockPostRepository) {},
			wantCode:   http.StatusBadRequest,
		},
		{
			name:       "invalid post type value",
			body:       `{"type":"INVALID","description":"hello"}`,
			setupMocks: func(r *mocks.MockPostRepository) {},
			wantCode:   http.StatusBadRequest,
		},
		{
			name: "repository failure on create",
			body: `{"type":"FEED","description":"hello world"}`,
			setupMocks: func(r *mocks.MockPostRepository) {
				r.On("Create", mock.Anything, mock.AnythingOfType("*models.Post")).
					Return(fmt.Errorf("db error"))
			},
			wantCode: http.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			postRepo := &mocks.MockPostRepository{}
			tc.setupMocks(postRepo)
			r := newMinimalPostRouter(t, postRepo)

			w := httptest.NewRecorder()
			req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts",
				strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)

			assert.Equal(t, tc.wantCode, w.Code)
			postRepo.AssertExpectations(t)
		})
	}
}

// --- GetPost ---

func TestPostHandler_GetPost(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("GetByID", mock.Anything, postTestPostID).
			Return(nil, fmt.Errorf("not found"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/v1/posts/"+postTestPostID, nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		postRepo.AssertExpectations(t)
	})
}

// --- DeletePost ---

func TestPostHandler_DeletePost(t *testing.T) {
	t.Run("post not found", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("GetByID", mock.Anything, postTestPostID).
			Return(nil, fmt.Errorf("not found"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID, nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("not post owner", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		otherUser := "other-user-999"
		post := testutil.CreateTestPost(postTestPostID, otherUser, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID, nil)
		r.ServeHTTP(w, req)

		// Authenticated but not the post's author → 403 Forbidden.
		assert.Equal(t, http.StatusForbidden, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("success", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		post := testutil.CreateTestPost(postTestPostID, postTestUserID, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		postRepo.On("Delete", mock.Anything, postTestPostID).Return(nil)
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID, nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		body := parseBody(t, w)
		assert.True(t, body["success"].(bool))
		postRepo.AssertExpectations(t)
	})

	t.Run("repo delete error", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		post := testutil.CreateTestPost(postTestPostID, postTestUserID, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		postRepo.On("Delete", mock.Anything, postTestPostID).Return(fmt.Errorf("db error"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID, nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		postRepo.AssertExpectations(t)
	})
}

// --- LikePost ---

func TestPostHandler_LikePost(t *testing.T) {
	t.Run("post not found", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("GetByID", mock.Anything, postTestPostID).
			Return(nil, fmt.Errorf("not found"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts/"+postTestPostID+"/like", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("success — own post so no notification goroutine", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		// Same owner as auth context → no notification goroutine started
		post := testutil.CreateTestPost(postTestPostID, postTestUserID, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		postRepo.On("LikePost", mock.Anything, postTestUserID, postTestPostID).Return(nil)
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts/"+postTestPostID+"/like", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		body := parseBody(t, w)
		assert.True(t, body["success"].(bool))
		postRepo.AssertExpectations(t)
	})

	t.Run("like repo error", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		post := testutil.CreateTestPost(postTestPostID, postTestUserID, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		postRepo.On("LikePost", mock.Anything, postTestUserID, postTestPostID).
			Return(fmt.Errorf("db error"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts/"+postTestPostID+"/like", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		postRepo.AssertExpectations(t)
	})
}

// --- UnlikePost ---

func TestPostHandler_UnlikePost(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("UnlikePost", mock.Anything, postTestUserID, postTestPostID).Return(nil)
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID+"/like", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("repo error", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("UnlikePost", mock.Anything, postTestUserID, postTestPostID).
			Return(fmt.Errorf("db error"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID+"/like", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		postRepo.AssertExpectations(t)
	})
}

// --- BookmarkPost ---

func TestPostHandler_BookmarkPost(t *testing.T) {
	t.Run("post not found", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("GetByID", mock.Anything, postTestPostID).
			Return(nil, fmt.Errorf("not found"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts/"+postTestPostID+"/bookmark", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("success", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		post := testutil.CreateTestPost(postTestPostID, postTestUserID, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		postRepo.On("BookmarkPost", mock.Anything, postTestUserID, postTestPostID).Return(nil)
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts/"+postTestPostID+"/bookmark", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("bookmark repo error", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		post := testutil.CreateTestPost(postTestPostID, postTestUserID, models.PostTypeFeed)
		postRepo.On("GetByID", mock.Anything, postTestPostID).Return(post, nil)
		postRepo.On("BookmarkPost", mock.Anything, postTestUserID, postTestPostID).
			Return(fmt.Errorf("db error"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/posts/"+postTestPostID+"/bookmark", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		postRepo.AssertExpectations(t)
	})
}

// --- UnbookmarkPost ---

func TestPostHandler_UnbookmarkPost(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("UnbookmarkPost", mock.Anything, postTestUserID, postTestPostID).Return(nil)
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID+"/bookmark", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		postRepo.AssertExpectations(t)
	})

	t.Run("repo error", func(t *testing.T) {
		postRepo := &mocks.MockPostRepository{}
		postRepo.On("UnbookmarkPost", mock.Anything, postTestUserID, postTestPostID).
			Return(fmt.Errorf("db error"))
		r := newMinimalPostRouter(t, postRepo)

		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodDelete, "/api/v1/posts/"+postTestPostID+"/bookmark", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		postRepo.AssertExpectations(t)
	})
}
