package handler

import (
	"net/http"
	"time"

	"github.com/mase/mase-server/internal/config"
	"github.com/mase/mase-server/internal/proxy"
)

type HealthResponse struct {
	Status       string `json:"status"`
	Service      string `json:"service"`
	Version      string `json:"version"`
	Timestamp    string `json:"timestamp"`
	APIURL       string `json:"api_url"`
	ProxyURL     string `json:"proxy_url"`
	PublicDomain string `json:"public_domain,omitempty"`
	ProxyEngine  string `json:"proxy_engine"`
	TLSEnabled   bool   `json:"tls_enabled"`
	TLSProxyPort int    `json:"tls_proxy_port,omitempty"`
}

func Health(cfg config.Config, _ *proxy.NginxManager) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, http.StatusOK, HealthResponse{
			Status:       "ok",
			Service:      "mase-server",
			Version:      "1.0.0",
			Timestamp:    time.Now().UTC().Format(time.RFC3339),
			APIURL:       cfg.APIBaseURL(),
			ProxyURL:     cfg.ProxyBaseURL(),
			PublicDomain: cfg.PublicDomain,
			ProxyEngine:  "nginx",
			TLSEnabled:   cfg.TLSEnabled,
			TLSProxyPort: cfg.TLSProxyPort,
		})
	}
}
