package admin

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/komari-monitor/komari/web/api"
)

func downloaderUpstreamURL() (*url.URL, error) {
	raw := strings.TrimSpace(os.Getenv("KOMARI_DOWNLOADER_UPSTREAM"))
	if raw == "" {
		raw = "http://video-dl:8000"
	}
	return url.Parse(raw)
}

// ProxyDownloader forwards authenticated admin requests (including SSE) to the internal video-dl service.
func ProxyDownloader(c *gin.Context) {
	target, err := downloaderUpstreamURL()
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, "invalid downloader upstream configuration")
		return
	}

	subPath := c.Param("filepath")
	if subPath == "" {
		subPath = "/"
	}
	if !strings.HasPrefix(subPath, "/") {
		subPath = "/" + subPath
	}

	secret := os.Getenv("VIDEO_DL_INTERNAL_SECRET")

	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Director: func(req *http.Request) {
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.URL.Path = subPath
			req.URL.RawPath = ""
			req.URL.RawQuery = c.Request.URL.RawQuery
			req.Host = target.Host
			if secret != "" {
				req.Header.Set("X-Internal-Secret", secret)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
			rw.Header().Set("Content-Type", "application/json; charset=utf-8")
			rw.WriteHeader(http.StatusServiceUnavailable)
			_, _ = rw.Write([]byte(`{"status":"error","message":"downloader service unavailable"}`))
		},
	}

	proxy.ServeHTTP(c.Writer, c.Request)
}
