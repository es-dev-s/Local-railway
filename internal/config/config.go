package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	APIHost            string
	APIPort            int
	ProxyHost          string
	ProxyPort          int
	TLSProxyPort       int
	TLSEnabled         bool
	TLSRedirectHTTP    bool
	CertDir            string
	TLSDomains         []string
	MkcertBin          string
	TLSInstallCA       bool
	AllowSelfSignedTLS bool
	DataDir            string
	AppsDir            string
	LogsDir            string
	NginxDir           string
	NginxBin           string
	PortRangeMin       int
	PortRangeMax       int
	GitTimeoutSec      int
}

func Load() Config {
	dataDir := envOrDefault("MASE_DATA_DIR", defaultDataDir())
	host := envOrDefault("MASE_HOST", "127.0.0.1")

	apiPort := envIntOrDefault("MASE_API_PORT", 0)
	if apiPort == 0 {
		apiPort = envIntOrDefault("MASE_PORT", 8081)
	}
	proxyPort := envIntOrDefault("MASE_PROXY_PORT", 8080)
	tlsProxyPort := envIntOrDefault("MASE_TLS_PROXY_PORT", 8443)
	certDir := envOrDefault("MASE_CERT_DIR", filepath.Join(dataDir, "certs"))
	nginxDir := envOrDefault("MASE_NGINX_DIR", filepath.Join(dataDir, "nginx"))

	tlsEnabled := envBoolOrDefault("MASE_TLS_ENABLED", true)
	tlsRedirect := envBoolOrDefault("MASE_TLS_REDIRECT_HTTP", true)

	defaultDomains := []string{"localhost", "127.0.0.1", "::1"}
	extraDomains := parseListEnv("MASE_TLS_DOMAINS")
	tlsDomains := append(defaultDomains, extraDomains...)

	return Config{
		APIHost:            host,
		APIPort:            apiPort,
		ProxyHost:          envOrDefault("MASE_PROXY_HOST", host),
		ProxyPort:          proxyPort,
		TLSProxyPort:       tlsProxyPort,
		TLSEnabled:         tlsEnabled,
		TLSRedirectHTTP:    tlsRedirect,
		CertDir:            certDir,
		TLSDomains:         uniqueStrings(tlsDomains),
		MkcertBin:          envOrDefault("MASE_MKCERT_BIN", ""),
		TLSInstallCA:       envBoolOrDefault("MASE_TLS_INSTALL_CA", false),
		AllowSelfSignedTLS: envBoolOrDefault("MASE_TLS_SELF_SIGNED_FALLBACK", true),
		DataDir:            dataDir,
		AppsDir:            filepath.Join(dataDir, "apps"),
		LogsDir:            filepath.Join(dataDir, "logs"),
		NginxDir:           nginxDir,
		NginxBin:           envOrDefault("MASE_NGINX_BIN", ""),
		PortRangeMin:       envIntOrDefault("MASE_PORT_MIN", 10000),
		PortRangeMax:       envIntOrDefault("MASE_PORT_MAX", 19999),
		GitTimeoutSec:      envIntOrDefault("MASE_GIT_TIMEOUT", 120),
	}
}

func (c Config) APIAddr() string {
	return c.APIHost + ":" + strconv.Itoa(c.APIPort)
}

func (c Config) ProxyAddr() string {
	if c.TLSEnabled {
		return c.ProxyHost + ":" + strconv.Itoa(c.TLSProxyPort)
	}
	return c.ProxyHost + ":" + strconv.Itoa(c.ProxyPort)
}

func (c Config) HTTPProxyAddr() string {
	return c.ProxyHost + ":" + strconv.Itoa(c.ProxyPort)
}

func (c Config) APIBaseURL() string {
	return "http://" + c.APIAddr()
}

func (c Config) ProxyBaseURL() string {
	scheme := "http"
	if c.TLSEnabled {
		scheme = "https"
	}
	return scheme + "://" + c.ProxyAddr()
}

func (c Config) Addr() string {
	return c.APIAddr()
}

func (c Config) BaseURL() string {
	return c.ProxyBaseURL()
}

func (c Config) CertFile() string {
	return filepath.Join(c.CertDir, "mase.pem")
}

func (c Config) KeyFile() string {
	return filepath.Join(c.CertDir, "mase-key.pem")
}

func defaultDataDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".mase")
	}
	return "./data"
}

func parseListEnv(key string) []string {
	raw := os.Getenv(key)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func uniqueStrings(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envIntOrDefault(key string, fallback int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func envBoolOrDefault(key string, fallback bool) bool {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return value
}
