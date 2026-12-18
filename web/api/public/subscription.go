package public

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/internal/subscription"
)

// ServeSubscription delivers the Clash Verge Rev YAML profile with Subscription-Userinfo headers.
func ServeSubscription(c *gin.Context) {
	token := c.Param("token")
	if !subscription.VerifyToken(token) {
		c.Status(http.StatusNotFound)
		return
	}

	rawYAML, err := subscription.ReadTemplate()
	if err != nil {
		if errors.Is(err, subscription.ErrTemplateNotReady) {
			c.String(http.StatusServiceUnavailable, "subscription template not configured")
			return
		}
		c.String(http.StatusInternalServerError, "failed to load subscription")
		return
	}

	st, err := subscription.GetState()
	if err != nil {
		c.String(http.StatusInternalServerError, "failed to load subscription state")
		return
	}

	traffic := subscription.ReadTraffic()
	c.Header("Content-Type", "text/yaml; charset=utf-8")
	c.Header("Subscription-Userinfo", subscription.FormatSubscriptionUserinfo(traffic, st.QuotaGB))
	c.Header("Profile-Update-Interval", "24")
	c.Header("Content-Disposition", `attachment; filename="AWS-Tokyo.yaml"`)
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.Data(http.StatusOK, "text/yaml; charset=utf-8", rawYAML)
}
