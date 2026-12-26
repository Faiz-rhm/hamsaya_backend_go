package middleware

import (
	"context"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/utils"
	"go.uber.org/zap"
)

type customAdminRoleReader interface {
	GetUserCustomRole(context.Context, string) (*models.CustomRole, error)
}

const customAdminRoleKey = "custom_admin_role"

// RequireCustomAdminPermission adds an allowlist check to the route's existing
// role requirement. Apply it after authentication and the base role check.
func RequireCustomAdminPermission(roles customAdminRoleReader, logger *zap.Logger, permission string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := GetUserID(c)
		if !ok || userID == "" {
			utils.SendError(c, http.StatusUnauthorized, "Authentication required", utils.ErrUnauthorized)
			c.Abort()
			return
		}

		role, err := roles.GetUserCustomRole(c.Request.Context(), userID)
		if err != nil {
			logger.Error("Failed to check custom admin permissions", zap.Error(err))
			utils.SendError(c, http.StatusServiceUnavailable, "Unable to check admin permissions", nil)
			c.Abort()
			return
		}
		if role != nil && !slices.Contains(role.Permissions, permission) {
			utils.SendError(c, http.StatusForbidden, "Admin permission required", utils.ErrForbidden)
			c.Abort()
			return
		}
		c.Set(customAdminRoleKey, role)
		c.Next()
	}
}

// AllowsCustomAdminPermission checks an additional permission after route
// middleware has loaded the role. Used when a request's scope depends on its body.
func AllowsCustomAdminPermission(c *gin.Context, permission string) bool {
	value, checked := c.Get(customAdminRoleKey)
	role, valid := value.(*models.CustomRole)
	return checked && valid && (role == nil || slices.Contains(role.Permissions, permission))
}
