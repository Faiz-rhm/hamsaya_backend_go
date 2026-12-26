package handlers

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/config"
	"github.com/stretchr/testify/require"
)

func TestAppVersionHandlerReturnsPlatformMarketingThresholds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewAppVersionHandler(config.AppVersionConfig{
		MinVersionIOS: "1.1.9", LatestVersionIOS: "1.1.11",
		MinVersionAndroid: "1.1.8", LatestVersionAndroid: "1.1.10",
		ForceUpdate: true,
	})

	for _, test := range []struct {
		platform string
		min      string
		latest   string
	}{
		{platform: "ios", min: "1.1.9", latest: "1.1.11"},
		{platform: "android", min: "1.1.8", latest: "1.1.10"},
	} {
		t.Run(test.platform, func(t *testing.T) {
			router := gin.New()
			router.GET("/version", handler.GetAppVersion)
			request := httptest.NewRequest("GET", "/version?platform="+test.platform, nil)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			require.Equal(t, 200, response.Code)
			require.Contains(t, response.Body.String(), `"min_version":"`+test.min+`"`)
			require.Contains(t, response.Body.String(), `"latest_version":"`+test.latest+`"`)
			require.Contains(t, response.Body.String(), `"force_update":true`)
		})
	}
}
