package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/auth"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/oauth").
		AddRoute(
			router.NewRoute("/providers", http.MethodGet).
				Handle(listOAuthProviders),
		).
		AddRoute(
			router.NewRoute("/:provider/start", http.MethodGet).
				Handle(startOAuth),
		).
		AddRoute(
			router.NewRoute("/:provider/callback", http.MethodGet).
				Handle(callbackOAuth),
		)

	router.NewGroupRouter("/api/v1/oauth").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/bindings", http.MethodGet).
				Handle(listMyOAuthBindings),
		).
		AddRoute(
			router.NewRoute("/bindings/:provider", http.MethodDelete).
				Handle(unbindMyOAuth),
		)
}

func oauthRequestBaseURL(c *gin.Context) string {
	scheme := "http"
	if requestIsHTTPS(c) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, c.Request.Host)
}

func listOAuthProviders(c *gin.Context) {
	resp.Success(c, op.OAuthListPublicProviders())
}

func startOAuth(c *gin.Context) {
	provider := strings.ToLower(strings.TrimSpace(c.Param("provider")))
	authURL, err := op.OAuthStartURL(c.Request.Context(), provider, oauthRequestBaseURL(c))
	if err != nil {
		if c.Query("mode") == "json" {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		c.Redirect(http.StatusFound, "/login?oauth_error="+url.QueryEscape(err.Error()))
		return
	}
	if c.Query("mode") == "json" {
		resp.Success(c, gin.H{"url": authURL})
		return
	}
	c.Redirect(http.StatusFound, authURL)
}

func callbackOAuth(c *gin.Context) {
	provider := strings.ToLower(strings.TrimSpace(c.Param("provider")))
	if errMsg := strings.TrimSpace(c.Query("error")); errMsg != "" {
		c.Redirect(http.StatusFound, "/login?oauth_error="+url.QueryEscape(errMsg))
		return
	}
	code := c.Query("code")
	state := c.Query("state")
	account, err := op.OAuthHandleCallback(c.Request.Context(), provider, code, state, oauthRequestBaseURL(c), c.ClientIP())
	if err != nil {
		c.Redirect(http.StatusFound, "/login?oauth_error="+url.QueryEscape(err.Error()))
		return
	}
	token, maxAge, err := auth.GenerateJWTToken(account, -1)
	if err != nil {
		c.Redirect(http.StatusFound, "/login?oauth_error="+url.QueryEscape("failed to issue session"))
		return
	}
	c.SetCookie("auth", token, maxAge, "/", "", requestIsHTTPS(c), true)
	c.Redirect(http.StatusFound, "/")
}

func listMyOAuthBindings(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	bindings, err := op.OAuthListUserBindings(c.Request.Context(), userID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, bindings)
}

func unbindMyOAuth(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	provider := strings.ToLower(strings.TrimSpace(c.Param("provider")))
	if err := op.OAuthUnbindProvider(c.Request.Context(), userID, provider); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"unbound": true})
}
