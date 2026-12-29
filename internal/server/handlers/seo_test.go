package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSEOEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/sitemap.xml", serveSitemapXML)
	r.GET("/robots.txt", serveRobotsTxt)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://example.com/sitemap.xml", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("sitemap status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "/leaderboard</loc>") || !strings.Contains(w.Body.String(), "/status</loc>") {
		t.Fatalf("unexpected sitemap body: %s", w.Body.String())
	}

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "https://example.com/robots.txt", nil)
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), "Sitemap:") || !strings.Contains(w2.Body.String(), "Disallow: /api/") {
		t.Fatalf("unexpected robots body: %s", w2.Body.String())
	}

	htmlOut := injectLeaderboardSEO(
		`<html><head><title>Old</title></head><body><div id="root"></div></body></html>`,
		"TokenMarket",
		"https://tt.xjj.se",
		[]gin.H{{"@type": "SoftwareApplication", "name": "gpt-4o"}},
	)
	for _, want := range []string{
		"AI Model Leaderboard",
		`property="og:title"`,
		`rel="canonical" href="https://tt.xjj.se/leaderboard"`,
		`application/ld+json`,
		`"gpt-4o"`,
	} {
		if !strings.Contains(htmlOut, want) {
			t.Fatalf("expected %q in injected HTML: %s", want, htmlOut)
		}
	}
}
