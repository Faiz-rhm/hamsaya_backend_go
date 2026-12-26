package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/internal/models"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type customAdminRoleReaderFunc func(context.Context, string) (*models.CustomRole, error)

func (fn customAdminRoleReaderFunc) GetUserCustomRole(ctx context.Context, userID string) (*models.CustomRole, error) {
	return fn(ctx, userID)
}

func TestRequireCustomAdminPermission(t *testing.T) {
	for _, tc := range []struct {
		name          string
		role          *models.CustomRole
		err           error
		initialStatus int
		wantStatus    int
	}{
		{name: "unassigned keeps base access", wantStatus: http.StatusNoContent},
		{name: "assigned permission allowed", role: &models.CustomRole{Permissions: []string{"POSTS_VIEW"}}, wantStatus: http.StatusNoContent},
		{name: "assigned permission cannot bypass the base role", role: &models.CustomRole{Permissions: []string{"POSTS_VIEW"}}, initialStatus: http.StatusForbidden, wantStatus: http.StatusForbidden},
		{name: "assigned role without permission denied", role: &models.CustomRole{Permissions: []string{"POSTS_DELETE"}}, wantStatus: http.StatusForbidden},
		{name: "empty role grants nothing", role: &models.CustomRole{}, wantStatus: http.StatusForbidden},
		{name: "lookup failure denies access", err: errors.New("database unavailable"), wantStatus: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := customAdminRoleReaderFunc(func(_ context.Context, userID string) (*models.CustomRole, error) {
				require.Equal(t, "admin", userID)
				return tc.role, tc.err
			})
			router := gin.New()
			router.GET("/review", func(c *gin.Context) {
				if tc.initialStatus != 0 {
					c.AbortWithStatus(tc.initialStatus)
					return
				}
				c.Set("user_id", "admin")
			}, RequireCustomAdminPermission(lookup, zap.NewNop(), "POSTS_VIEW"), func(c *gin.Context) {
				c.Status(http.StatusNoContent)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/review", nil))
			require.Equal(t, tc.wantStatus, response.Code)
		})
	}
}
