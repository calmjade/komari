package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/internal/subscription"
	"github.com/komari-monitor/komari/web/api"
)

type subscriptionPayload struct {
	SubURL         string                     `json:"sub_url"`
	ClashImportURL string                     `json:"clash_import_url"`
	QuotaGB        int64                      `json:"quota_gb"`
	QuotaBytes     int64                      `json:"quota_bytes"`
	TokenUpdatedAt string                     `json:"token_updated_at"`
	ResetCount     int                        `json:"reset_count"`
	Traffic        subscription.TrafficStats  `json:"traffic"`
	Nodes          []subscription.NodeSummary `json:"nodes"`
	TemplateReady  bool                       `json:"template_ready"`
}

func resolvePublicOrigin(c *gin.Context) string {
	proto := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0])
	if proto != "http" && proto != "https" {
		if c.Request.TLS != nil {
			proto = "https"
		} else {
			proto = "https"
		}
	}
	host := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = strings.TrimSpace(c.Request.Host)
	}
	if host == "" {
		host = "tz.calmjade.com"
	}
	return fmt.Sprintf("%s://%s", proto, host)
}

func buildSubscriptionPayload(c *gin.Context, st subscription.State) subscriptionPayload {
	origin := resolvePublicOrigin(c)
	subURL := fmt.Sprintf("%s/sub/%s", origin, st.Token)
	clashImportURL := fmt.Sprintf(
		"clash://install-config?url=%s&name=%s",
		url.QueryEscape(subURL),
		url.QueryEscape("AWS-Tokyo"),
	)
	_, tplErr := subscription.ReadTemplate()
	return subscriptionPayload{
		SubURL:         subURL,
		ClashImportURL: clashImportURL,
		QuotaGB:        st.QuotaGB,
		QuotaBytes:     subscription.QuotaBytes(st.QuotaGB),
		TokenUpdatedAt: st.TokenUpdatedAt,
		ResetCount:     st.ResetCount,
		Traffic:        subscription.ReadTraffic(),
		Nodes:          subscription.ReadNodesSummary(),
		TemplateReady:  tplErr == nil,
	}
}

func GetSubscription(c *gin.Context) {
	st, err := subscription.GetState()
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, fmt.Sprintf("failed to load subscription: %v", err))
		return
	}
	api.RespondSuccess(c, buildSubscriptionPayload(c, st))
}

func ResetSubscription(c *gin.Context) {
	st, err := subscription.ResetToken()
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, fmt.Sprintf("failed to reset subscription: %v", err))
		return
	}
	api.RespondSuccess(c, buildSubscriptionPayload(c, st))
}

func UpdateSubscriptionQuota(c *gin.Context) {
	var req struct {
		QuotaGB int64 `json:"quota_gb"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		api.RespondError(c, http.StatusBadRequest, "invalid request body")
		return
	}
	st, err := subscription.UpdateQuotaGB(req.QuotaGB)
	if err != nil {
		if errors.Is(err, subscription.ErrInvalidQuota) {
			api.RespondError(c, http.StatusBadRequest, err.Error())
			return
		}
		api.RespondError(c, http.StatusInternalServerError, fmt.Sprintf("failed to update quota: %v", err))
		return
	}
	api.RespondSuccess(c, buildSubscriptionPayload(c, st))
}
