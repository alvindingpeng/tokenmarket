package handlers

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/public").
		AddRoute(
			router.NewRoute("/leaderboard", http.MethodGet).
				Handle(listPublicLeaderboard),
		)
}

// LeaderboardProvider represents one available provider route under a model.
type LeaderboardProvider struct {
	ChannelCode   string  `json:"channel_code"`
	Provider      string  `json:"provider"`
	InputPrice    float64 `json:"input_price"`
	OutputPrice   float64 `json:"output_price"`
	PriceCurrency string  `json:"price_currency"`
	LatencyMs     float64 `json:"latency_ms"`
	Uptime7d      float64 `json:"uptime_7d"`
	Samples       int     `json:"samples"`
	Available     bool    `json:"available"`
	MetricsSource string  `json:"metrics_source"`
}

// LeaderboardModel is a public OpenRouter-style comparison row for a model.
type LeaderboardModel struct {
	Name           string                `json:"name"`
	Brand          string                `json:"brand"`
	Kind           string                `json:"kind"`
	MinInputPrice  float64               `json:"min_input_price"`
	MinOutputPrice float64               `json:"min_output_price"`
	PriceCurrency  string                `json:"price_currency"`
	AvgLatencyMs   float64               `json:"avg_latency_ms"`
	Uptime7d       float64               `json:"uptime_7d"`
	Requests7d     int                   `json:"requests_7d"`
	ProviderCount  int                   `json:"provider_count"`
	Available      bool                  `json:"available"`
	MetricsSource  string                `json:"metrics_source"`
	Providers      []LeaderboardProvider `json:"providers"`
}

func listPublicLeaderboard(c *gin.Context) {
	catalog := buildMarketCatalog(c, model.Scope{Role: model.RoleUser})
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	sortBy := strings.ToLower(strings.TrimSpace(c.Query("sort")))

	rows := make([]LeaderboardModel, 0, len(catalog.Models))
	for _, entry := range catalog.Models {
		if q != "" && !strings.Contains(strings.ToLower(entry.Name), q) && !strings.Contains(strings.ToLower(entry.Brand), q) {
			continue
		}
		providers := make([]LeaderboardProvider, 0, len(entry.Channels))
		var minIn, minOut float64
		var currency string
		availCount := 0
		kind := "text"
		for _, ch := range entry.Channels {
			if ch.Kind != "" {
				kind = string(ch.Kind)
			}
			p := LeaderboardProvider{
				ChannelCode:   ch.ChannelCode,
				Provider:      ch.ChannelCode,
				InputPrice:    ch.UserPrice.Input,
				OutputPrice:   ch.UserPrice.Output,
				PriceCurrency: ch.PriceCurrency,
				LatencyMs:     ch.WaitMs,
				Uptime7d:      ch.Success,
				Samples:       ch.Samples,
				Available:     ch.Available,
				MetricsSource: ch.MetricsSource,
			}
			providers = append(providers, p)
			if ch.Available {
				availCount++
				if !ch.Unpriced && ch.UserPrice.Input > 0 {
					if minIn == 0 || ch.UserPrice.Input < minIn {
						minIn = ch.UserPrice.Input
						minOut = ch.UserPrice.Output
						currency = ch.PriceCurrency
					}
				}
			}
		}
		sort.SliceStable(providers, func(i, j int) bool {
			if providers[i].Available != providers[j].Available {
				return providers[i].Available
			}
			if providers[i].InputPrice > 0 && providers[j].InputPrice > 0 && providers[i].InputPrice != providers[j].InputPrice {
				return providers[i].InputPrice < providers[j].InputPrice
			}
			return providers[i].Uptime7d > providers[j].Uptime7d
		})

		rows = append(rows, LeaderboardModel{
			Name:           entry.Name,
			Brand:          entry.Brand,
			Kind:           kind,
			MinInputPrice:  minIn,
			MinOutputPrice: minOut,
			PriceCurrency:  currency,
			AvgLatencyMs:   entry.WaitMs,
			Uptime7d:       entry.Success,
			Requests7d:     entry.Samples,
			ProviderCount:  len(providers),
			Available:      availCount > 0,
			MetricsSource:  entry.MetricsSource,
			Providers:      providers,
		})
	}

	sort.SliceStable(rows, func(i, j int) bool {
		switch sortBy {
		case "price":
			pi, pj := rows[i].MinInputPrice, rows[j].MinInputPrice
			if (pi > 0) != (pj > 0) {
				return pi > 0
			}
			if pi != pj {
				return pi < pj
			}
		case "latency":
			li, lj := rows[i].AvgLatencyMs, rows[j].AvgLatencyMs
			if (li > 0) != (lj > 0) {
				return li > 0
			}
			if li != lj {
				return li < lj
			}
		case "uptime":
			if rows[i].Uptime7d != rows[j].Uptime7d {
				return rows[i].Uptime7d > rows[j].Uptime7d
			}
		case "requests":
			if rows[i].Requests7d != rows[j].Requests7d {
				return rows[i].Requests7d > rows[j].Requests7d
			}
		default:
			if rows[i].Requests7d != rows[j].Requests7d {
				return rows[i].Requests7d > rows[j].Requests7d
			}
		}
		return rows[i].Name < rows[j].Name
	})

	c.Header("Cache-Control", "public, max-age=30")
	resp.Success(c, gin.H{
		"models":     rows,
		"updated_at": time.Now(),
	})
}
