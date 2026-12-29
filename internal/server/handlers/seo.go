package handlers

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/alvindingpeng/switchyard/static"
	"github.com/gin-gonic/gin"
)

var titleTagRegex = regexp.MustCompile(`(?is)<title>.*?</title>`)

func init() {
	router.NewGroupRouter("/leaderboard").
		AddRoute(router.NewRoute("", http.MethodGet).Handle(publicLeaderboardSEO)).
		AddRoute(router.NewRoute("/", http.MethodGet).Handle(redirectLeaderboardCanonical))

	router.NewGroupRouter("").
		AddRoute(router.NewRoute("/sitemap.xml", http.MethodGet).Handle(serveSitemapXML)).
		AddRoute(router.NewRoute("/robots.txt", http.MethodGet).Handle(serveRobotsTxt))
}

func redirectLeaderboardCanonical(c *gin.Context) {
	target := "/leaderboard"
	if q := c.Request.URL.RawQuery; q != "" {
		target += "?" + q
	}
	c.Redirect(http.StatusMovedPermanently, target)
}

func publicSiteOrigin(c *gin.Context) string {
	if base, err := op.SettingGetString(model.SettingKeyRechargeNotifyBase); err == nil {
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if strings.HasPrefix(base, "http://") || strings.HasPrefix(base, "https://") {
			return base
		}
	}
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := c.Request.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func readEmbeddedIndexHTML() string {
	if raw, err := readStaticFile("index.html"); err == nil && len(raw) > 0 {
		return string(raw)
	}
	if gz, err := readStaticFile("index.html.gz"); err == nil && len(gz) > 0 {
		r, gErr := gzip.NewReader(strings.NewReader(string(gz)))
		if gErr == nil {
			defer r.Close()
			if raw, rErr := io.ReadAll(r); rErr == nil && len(raw) > 0 {
				return string(raw)
			}
		}
	}
	return `<!doctype html><html lang="zh-Hans"><head><meta charset="utf-8"><title>Switchyard</title></head><body><div id="root"></div></body></html>`
}

func readStaticFile(name string) ([]byte, error) {
	f, err := static.StaticFS.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func injectLeaderboardSEO(indexHTML, siteName, origin string, items []gin.H) string {
	pageTitle := fmt.Sprintf("AI Model Leaderboard & Pricing | %s", siteName)
	desc := fmt.Sprintf("Compare live latency, 7-day uptime, and transparent pricing across %d+ AI models on %s.", len(items), siteName)
	canonical := origin + "/leaderboard"

	ld := gin.H{
		"@context": "https://schema.org",
		"@type":    "ItemList",
		"name":     pageTitle,
		"url":      canonical,
		"itemListElement": func() []gin.H {
			out := make([]gin.H, 0, len(items))
			for idx, it := range items {
				out = append(out, gin.H{
					"@type":    "ListItem",
					"position": idx + 1,
					"item":     it,
				})
			}
			return out
		}(),
	}
	ldBytes, _ := json.Marshal(ld)

	metaBlock := fmt.Sprintf(
		`<title>%s</title>
<meta name="description" content="%s" />
<link rel="canonical" href="%s" />
<meta property="og:title" content="%s" />
<meta property="og:description" content="%s" />
<meta property="og:type" content="website" />
<meta property="og:url" content="%s" />
<script type="application/ld+json">%s</script>`,
		html.EscapeString(pageTitle),
		html.EscapeString(desc),
		html.EscapeString(canonical),
		html.EscapeString(pageTitle),
		html.EscapeString(desc),
		html.EscapeString(canonical),
		string(ldBytes),
	)

	if titleTagRegex.MatchString(indexHTML) {
		return titleTagRegex.ReplaceAllString(indexHTML, metaBlock)
	}
	if strings.Contains(indexHTML, "</head>") {
		return strings.Replace(indexHTML, "</head>", metaBlock+"\n</head>", 1)
	}
	return indexHTML
}

func publicLeaderboardSEO(c *gin.Context) {
	siteName, _ := op.SettingGetString(model.SettingKeySiteName)
	if strings.TrimSpace(siteName) == "" {
		siteName = "Switchyard"
	}
	origin := publicSiteOrigin(c)
	catalog := buildMarketCatalog(c, model.Scope{Role: model.RoleUser})

	const maxLDItems = 30
	ldItems := make([]gin.H, 0, min(maxLDItems, len(catalog.Models)))
	for _, entry := range catalog.Models {
		if len(ldItems) >= maxLDItems {
			break
		}
		var minPrice float64
		for _, ch := range entry.Channels {
			if ch.Available && !ch.Unpriced && ch.UserPrice.Input > 0 {
				if minPrice == 0 || ch.UserPrice.Input < minPrice {
					minPrice = ch.UserPrice.Input
				}
			}
		}
		item := gin.H{
			"@type": "SoftwareApplication",
			"name":  entry.Name,
			"url":   origin + "/leaderboard?q=" + entry.Name,
		}
		if minPrice > 0 {
			item["offers"] = gin.H{
				"@type":         "Offer",
				"price":         fmt.Sprintf("%.6f", minPrice),
				"priceCurrency": "USD",
			}
		}
		ldItems = append(ldItems, item)
	}

	rendered := injectLeaderboardSEO(readEmbeddedIndexHTML(), siteName, origin, ldItems)
	c.Header("Cache-Control", "public, max-age=120")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(rendered))
}

func serveSitemapXML(c *gin.Context) {
	origin := publicSiteOrigin(c)
	today := time.Now().Format("2006-01-02")
	xmlBody := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url>
    <loc>%s/</loc>
    <lastmod>%s</lastmod>
    <changefreq>daily</changefreq>
    <priority>1.0</priority>
  </url>
  <url>
    <loc>%s/leaderboard</loc>
    <lastmod>%s</lastmod>
    <changefreq>hourly</changefreq>
    <priority>0.9</priority>
  </url>
  <url>
    <loc>%s/status</loc>
    <lastmod>%s</lastmod>
    <changefreq>hourly</changefreq>
    <priority>0.7</priority>
  </url>
</urlset>
`, html.EscapeString(origin), today, html.EscapeString(origin), today, html.EscapeString(origin), today)
	c.Header("Cache-Control", "public, max-age=3600")
	c.Data(http.StatusOK, "application/xml; charset=utf-8", []byte(xmlBody))
}

func serveRobotsTxt(c *gin.Context) {
	origin := publicSiteOrigin(c)
	body := fmt.Sprintf("User-agent: *\nAllow: /\nAllow: /leaderboard\nAllow: /status\nDisallow: /api/\nDisallow: /v1/\nDisallow: /v1beta/\nSitemap: %s/sitemap.xml\n", origin)
	c.Header("Cache-Control", "public, max-age=3600")
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(body))
}
