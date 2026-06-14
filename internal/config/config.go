package config

import (
	"fmt"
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
	PublicDomain       string
	PublicIP           string
	SubdomainRouting   bool
	TLSEnabled         bool
	TLSRedirectHTTP    bool
	TLSStandardPorts   bool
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
	loadEnvFile("/etc/mase/mase.env")
	loadEnvFile(".env")
	dataDir := envOrDefault("MASE_DATA_DIR", defaultDataDir())
	loadEnvFile(filepath.Join(dataDir, "mase.env"))
	host := envOrDefault("MASE_HOST", defaultAPIHost())
	publicDomain := strings.ToLower(strings.TrimSpace(envOrDefault("MASE_PUBLIC_DOMAIN", "")))
	publicIP := strings.TrimSpace(envOrDefault("MASE_PUBLIC_IP", ""))

	apiPort := envIntOrDefault("MASE_API_PORT", 0)
	if apiPort == 0 {
		apiPort = envIntOrDefault("MASE_PORT", 8081)
	}

	hasPublicDomain := publicDomain != ""
	tlsStandardPorts := envBoolOrDefault("MASE_TLS_STANDARD_PORTS", hasPublicDomain)

	defaultHTTPPort := 8080
	defaultHTTPSPort := 8443
	if tlsStandardPorts {
		defaultHTTPPort = 80
		defaultHTTPSPort = 443
	}

	proxyPort := envIntOrDefault("MASE_PROXY_PORT", defaultHTTPPort)
	tlsProxyPort := envIntOrDefault("MASE_TLS_PROXY_PORT", defaultHTTPSPort)

	certDir := envOrDefault("MASE_CERT_DIR", filepath.Join(dataDir, "certs"))
	nginxDir := envOrDefault("MASE_NGINX_DIR", filepath.Join(dataDir, "nginx"))

	tlsEnabled := envBoolOrDefault("MASE_TLS_ENABLED", true)
	tlsRedirect := envBoolOrDefault("MASE_TLS_REDIRECT_HTTP", true)

	subdomainRouting := envBoolOrDefault("MASE_SUBDOMAIN_ROUTING", publicDomain != "")

	proxyHost := envOrDefault("MASE_PROXY_HOST", host)
	if publicDomain != "" && os.Getenv("MASE_PROXY_HOST") == "" {
		proxyHost = "0.0.0.0"
	}

	defaultDomains := []string{"localhost", "127.0.0.1", "::1"}
	if publicDomain != "" {
		defaultDomains = append(defaultDomains, publicDomain, "www."+publicDomain, "*."+publicDomain)
	}
	if publicIP != "" {
		defaultDomains = append(defaultDomains, publicIP)
	}
	extraDomains := parseListEnv("MASE_TLS_DOMAINS")
	tlsDomains := uniqueStrings(append(defaultDomains, extraDomains...))

	return Config{
		APIHost:            host,
		APIPort:            apiPort,
		ProxyHost:          proxyHost,
		ProxyPort:          proxyPort,
		TLSProxyPort:       tlsProxyPort,
		PublicDomain:       publicDomain,
		PublicIP:           publicIP,
		SubdomainRouting:   subdomainRouting,
		TLSEnabled:         tlsEnabled,
		TLSRedirectHTTP:    tlsRedirect,
		TLSStandardPorts:   tlsStandardPorts,
		CertDir:            certDir,
		TLSDomains:         tlsDomains,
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

func (c Config) ProxyListenAddr() string {
	port := c.ProxyPort
	if c.TLSEnabled {
		port = c.TLSProxyPort
	}
	return c.ProxyHost + ":" + strconv.Itoa(port)
}

func (c Config) ProxyAddr() string {
	return c.ProxyListenAddr()
}

func (c Config) HTTPProxyAddr() string {
	return c.ProxyHost + ":" + strconv.Itoa(c.ProxyPort)
}

func (c Config) APIBaseURL() string {
	return "http://" + c.APIAddr()
}

func (c Config) ProxyBaseURL() string {
	if c.PublicDomain != "" {
		return c.publicURL(c.PublicDomain, c.tlsPort())
	}
	return c.publicURL(c.proxyHostForURL(), c.tlsPort())
}

func (c Config) AppPublicURL(subdomain string) string {
	subdomain = strings.ToLower(strings.TrimSpace(subdomain))
	if subdomain == "" {
		subdomain = "app"
	}

	if c.PublicDomain != "" && c.SubdomainRouting {
		host := subdomain + "." + c.PublicDomain
		return c.publicURL(host, c.tlsPort())
	}

	return c.publicURL(c.proxyHostForURL(), c.tlsPort()) + "/apps/placeholder/"
}

func (c Config) AppURLForID(appID, subdomain string) string {
	if c.PublicDomain != "" && c.SubdomainRouting {
		subdomain = strings.ToLower(strings.TrimSpace(subdomain))
		if subdomain == "" {
			subdomain = "app"
		}
		return c.publicURL(subdomain+"."+c.PublicDomain, c.tlsPort()) + "/"
	}
	return c.publicURL(c.proxyHostForURL(), c.tlsPort()) + "/apps/" + appID + "/"
}

func (c Config) proxyHostForURL() string {
	if c.PublicDomain != "" {
		return c.PublicDomain
	}
	if c.ProxyHost == "0.0.0.0" {
		return "127.0.0.1"
	}
	return c.ProxyHost
}

func (c Config) tlsPort() int {
	if !c.TLSEnabled {
		if c.TLSStandardPorts {
			return 0
		}
		return c.ProxyPort
	}
	if c.TLSStandardPorts {
		return 0
	}
	return c.TLSProxyPort
}

func (c Config) publicURL(host string, port int) string {
	scheme := "http"
	if c.TLSEnabled {
		scheme = "https"
	}
	if port > 0 && port != 443 && port != 80 {
		return fmt.Sprintf("%s://%s:%d", scheme, host, port)
	}
	if !c.TLSEnabled && port == 0 && c.ProxyPort != 80 {
		return fmt.Sprintf("%s://%s:%d", scheme, host, c.ProxyPort)
	}
	return fmt.Sprintf("%s://%s", scheme, host)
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

func defaultAPIHost() string {
	if envOrDefault("MASE_PUBLIC_DOMAIN", "") != "" {
		return "0.0.0.0"
	}
	return "127.0.0.1"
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

func loadEnvFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if os.Getenv(key) == "" {
			os.Setenv(key, value)
		}
	}
}
