package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/config"
	"github.com/hamsaya/backend/internal/utils"
)

// AppVersionHandler serves the in-app update gate. The mobile app calls this on
// launch and compares its own build number against the returned thresholds.
// Backend-driven (not Play/iTunes scraping) so it works in Afghanistan where
// Google is blocked.
type AppVersionHandler struct {
	cfg config.AppVersionConfig
}

// NewAppVersionHandler builds the handler from the loaded config.
func NewAppVersionHandler(cfg config.AppVersionConfig) *AppVersionHandler {
	return &AppVersionHandler{cfg: cfg}
}

// AppVersionResponse is what the mobile gate consumes.
type AppVersionResponse struct {
	Platform      string `json:"platform"`
	MinBuild      int    `json:"min_build"`    // below this → force update (block)
	LatestBuild   int    `json:"latest_build"` // below this → soft prompt
	MinVersion    string `json:"min_version"`
	LatestVersion string `json:"latest_version"`
	StoreURL      string `json:"store_url"`
	// ForceUpdate promotes the soft prompt to a blocking one: below
	// LatestBuild is treated exactly like below MinBuild. Set via
	// APP_FORCE_UPDATE when every release must be mandatory.
	ForceUpdate bool `json:"force_update"`
}

// GetAppVersion handles GET /api/v1/app/version?platform=ios|android
//
// Public (no auth) — the gate runs before login. Unknown/missing platform
// defaults to android. Returns zeros when unconfigured, which the app treats as
// "no update required" (gate is opt-in via env).
func (h *AppVersionHandler) GetAppVersion(c *gin.Context) {
	platform := c.Query("platform")

	resp := AppVersionResponse{Platform: platform, ForceUpdate: h.cfg.ForceUpdate}
	switch platform {
	case "ios":
		resp.MinBuild = h.cfg.MinBuildIOS
		resp.LatestBuild = h.cfg.LatestBuildIOS
		resp.MinVersion = h.cfg.MinVersionIOS
		resp.LatestVersion = h.cfg.LatestVersionIOS
		resp.StoreURL = h.cfg.StoreURLIOS
	default:
		resp.Platform = "android"
		resp.MinBuild = h.cfg.MinBuildAndroid
		resp.LatestBuild = h.cfg.LatestBuildAndroid
		resp.MinVersion = h.cfg.MinVersionAndroid
		resp.LatestVersion = h.cfg.LatestVersionAndroid
		resp.StoreURL = h.cfg.StoreURLAndroid
	}

	utils.SendSuccess(c, http.StatusOK, "App version info", resp)
}

// OpenApp handles GET /api/v1/app/open — a platform-aware redirect used as the
// "Open Hamsaya" target in emails (which can't run JS to branch by device).
// It reads the User-Agent and 302-redirects: iOS → App Store, Android → Play
// Store, anything else → the website. Lets one static email link route every
// recipient to the right place.
//
// Public, no auth. When AASA/assetlinks are hosted, an installed app will
// intercept this via universal/app links before the redirect even runs.
func (h *AppVersionHandler) OpenApp(c *gin.Context) {
	ua := strings.ToLower(c.Request.UserAgent())

	target := "https://hamsaya.af"
	switch {
	case strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad") || strings.Contains(ua, "ipod"):
		if h.cfg.StoreURLIOS != "" {
			target = h.cfg.StoreURLIOS
		}
	case strings.Contains(ua, "android"):
		if h.cfg.StoreURLAndroid != "" {
			target = h.cfg.StoreURLAndroid
		}
	}

	// 302 (temporary) so the device UA is re-evaluated on every click rather
	// than cached to one store.
	c.Redirect(http.StatusFound, target)
}
