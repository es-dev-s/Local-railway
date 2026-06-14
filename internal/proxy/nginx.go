package proxy

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mase/mase-server/internal/config"
)

type NginxManager struct {
	cfg    config.Config
	logger *slog.Logger
	mu     sync.Mutex
	bin    string
}

func NewNginxManager(cfg config.Config, logger *slog.Logger) (*NginxManager, error) {
	m := &NginxManager{cfg: cfg, logger: logger}
	bin, err := m.resolveBinary()
	if err != nil {
		return nil, err
	}
	m.bin = bin
	if err := m.ensureLayout(); err != nil {
		return nil, err
	}
	if err := m.writeMainConfig(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *NginxManager) Start(ctx context.Context) error {
	if err := m.ensureRunning(ctx); err != nil {
		return err
	}
	m.logger.Info("nginx reverse proxy ready",
		"listen", m.cfg.ProxyAddr(),
		"tls", m.cfg.TLSEnabled,
		"config", m.cfg.NginxDir,
	)
	return nil
}

func (m *NginxManager) Stop() {
	_ = m.signal("quit")
}

func (m *NginxManager) RegisterApp(appID string, port int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if port <= 0 {
		return fmt.Errorf("invalid port for app %s", appID)
	}

	if err := m.writeAppConfigLocked(appID, port); err != nil {
		return err
	}
	return m.reload()
}

func (m *NginxManager) UnregisterApp(appID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	path := m.appConfigPath(appID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return m.reload()
}

func (m *NginxManager) SyncApps(apps []AppRoute) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.appsConfigDir(), 0o755); err != nil {
		return err
	}

	entries, _ := os.ReadDir(m.appsConfigDir())
	keep := map[string]struct{}{}
	for _, app := range apps {
		if app.Port <= 0 {
			continue
		}
		keep[app.ID+".conf"] = struct{}{}
		if err := m.writeAppConfigLocked(app.ID, app.Port); err != nil {
			return err
		}
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			if _, ok := keep[entry.Name()]; !ok {
				_ = os.Remove(filepath.Join(m.appsConfigDir(), entry.Name()))
			}
		}
	}

	if m.isListening(m.cfg.ProxyAddr()) {
		return m.reload()
	}
	return nil
}

type AppRoute struct {
	ID   string
	Port int
}

func (m *NginxManager) ProxyBaseURL() string {
	return m.cfg.ProxyBaseURL()
}

func (m *NginxManager) AppURL(appID string) string {
	return m.cfg.ProxyBaseURL() + "/apps/" + appID + "/"
}

func (m *NginxManager) ensureLayout() error {
	dirs := []string{
		m.cfg.NginxDir,
		filepath.Join(m.cfg.NginxDir, "conf"),
		m.appsConfigDir(),
		filepath.Join(m.cfg.NginxDir, "logs"),
		filepath.Join(m.cfg.NginxDir, "temp"),
		filepath.Join(m.cfg.NginxDir, "client_body_temp"),
		filepath.Join(m.cfg.NginxDir, "proxy_temp"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(m.cfg.NginxDir, "conf", "mime.types"), []byte(mimeTypes), 0o644)
}

func (m *NginxManager) appsConfigDir() string {
	return filepath.Join(m.cfg.NginxDir, "conf", "apps")
}

func (m *NginxManager) mainConfigPath() string {
	return filepath.Join(m.cfg.NginxDir, "conf", "nginx.conf")
}

func (m *NginxManager) appConfigPath(appID string) string {
	return filepath.Join(m.appsConfigDir(), appID+".conf")
}

func (m *NginxManager) writeMainConfig() error {
	var conf string

	if m.cfg.TLSEnabled {
		conf = fmt.Sprintf(`worker_processes  1;
error_log  %s;
pid        %s;

events {
    worker_connections  1024;
}

http {
    include       %s;
    default_type  application/octet-stream;
    sendfile      on;
    keepalive_timeout  65;
    server_tokens off;

    map $http_upgrade $connection_upgrade {
        default upgrade;
        ''      close;
    }

    server {
        listen       %s ssl;
        server_name  localhost;

        ssl_certificate     %s;
        ssl_certificate_key %s;
        ssl_protocols       TLSv1.2 TLSv1.3;
        ssl_ciphers         HIGH:!aNULL:!MD5;
        ssl_prefer_server_ciphers on;

        client_max_body_size 100m;
        proxy_connect_timeout 60s;
        proxy_send_timeout    300s;
        proxy_read_timeout    300s;

        include %s;

        location / {
            return 404;
        }
    }
%s}
`,
			nginxPath(filepath.Join(m.cfg.NginxDir, "logs", "error.log")),
			nginxPath(filepath.Join(m.cfg.NginxDir, "nginx.pid")),
			nginxPath(filepath.Join(m.cfg.NginxDir, "conf", "mime.types")),
			m.cfg.ProxyAddr(),
			nginxPath(m.cfg.CertFile()),
			nginxPath(m.cfg.KeyFile()),
			nginxPath(filepath.Join(m.appsConfigDir(), "*.conf")),
			m.httpRedirectBlock(),
		)
	} else {
		conf = fmt.Sprintf(`worker_processes  1;
error_log  %s;
pid        %s;

events {
    worker_connections  1024;
}

http {
    include       %s;
    default_type  application/octet-stream;
    sendfile      on;
    keepalive_timeout  65;
    server_tokens off;

    map $http_upgrade $connection_upgrade {
        default upgrade;
        ''      close;
    }

    server {
        listen       %s;
        server_name  localhost;

        client_max_body_size 100m;
        proxy_connect_timeout 60s;
        proxy_send_timeout    300s;
        proxy_read_timeout    300s;

        include %s;

        location / {
            return 404;
        }
    }
}
`,
			nginxPath(filepath.Join(m.cfg.NginxDir, "logs", "error.log")),
			nginxPath(filepath.Join(m.cfg.NginxDir, "nginx.pid")),
			nginxPath(filepath.Join(m.cfg.NginxDir, "conf", "mime.types")),
			m.cfg.ProxyAddr(),
			nginxPath(filepath.Join(m.appsConfigDir(), "*.conf")),
		)
	}
	return os.WriteFile(m.mainConfigPath(), []byte(conf), 0o644)
}

func (m *NginxManager) httpRedirectBlock() string {
	if !m.cfg.TLSRedirectHTTP || m.cfg.ProxyPort == m.cfg.TLSProxyPort {
		return ""
	}
	return fmt.Sprintf(`
    server {
        listen       %s;
        server_name  localhost;
        return 301 https://$host:%d$request_uri;
    }
`, m.cfg.HTTPProxyAddr(), m.cfg.TLSProxyPort)
}

func (m *NginxManager) writeAppConfig(appID string, port int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writeAppConfigLocked(appID, port)
}

func (m *NginxManager) writeAppConfigLocked(appID string, port int) error {
	location := "/apps/" + appID + "/"
	upstream := fmt.Sprintf("http://127.0.0.1:%d", port)

	conf := fmt.Sprintf(`location %s {
    proxy_pass %s;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Prefix %s;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;
    proxy_buffering off;
    proxy_redirect off;
}
`, location, upstream+"/", location)

	return os.WriteFile(m.appConfigPath(appID), []byte(conf), 0o644)
}

func (m *NginxManager) ensureRunning(ctx context.Context) error {
	if m.isListening(m.cfg.ProxyAddr()) {
		return m.reload()
	}

	if err := m.startNginx(ctx); err != nil {
		return err
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m.isListening(m.cfg.ProxyAddr()) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("nginx did not start listening on %s", m.cfg.ProxyAddr())
}

func (m *NginxManager) startNginx(ctx context.Context) error {
	if runtime.GOOS == "windows" {
		// Windows nginx may block the starter process; launch detached.
		cmd := exec.CommandContext(ctx, "cmd", "/C", "start", "/B", "", m.bin, "-p", m.cfg.NginxDir, "-c", m.mainConfigPath())
		cmd.Dir = m.cfg.NginxDir
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("start nginx: %w", err)
		}
		return nil
	}

	cmd := exec.CommandContext(ctx, m.bin, "-p", m.cfg.NginxDir, "-c", m.mainConfigPath())
	cmd.Dir = m.cfg.NginxDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("start nginx: %s: %w", strings.TrimSpace(string(output)), err)
	}
	return nil
}

func (m *NginxManager) reload() error {
	if err := m.signal("reload"); err != nil {
		return m.ensureRunning(context.Background())
	}
	return nil
}

func (m *NginxManager) signal(action string) error {
	cmd := exec.Command(m.bin, "-p", m.cfg.NginxDir, "-s", action)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("nginx -s %s: %s: %w", action, strings.TrimSpace(string(output)), err)
	}
	return nil
}

func (m *NginxManager) isListening(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (m *NginxManager) resolveBinary() (string, error) {
	if m.cfg.NginxBin != "" {
		if fileExists(m.cfg.NginxBin) {
			return m.cfg.NginxBin, nil
		}
		return "", fmt.Errorf("MASE_NGINX_BIN not found: %s", m.cfg.NginxBin)
	}

	if path, err := exec.LookPath("nginx"); err == nil {
		return path, nil
	}

	candidates := []string{
		`C:\nginx\nginx.exe`,
		`C:\Program Files\nginx\nginx.exe`,
		`C:\tools\nginx\nginx.exe`,
	}
	if runtime.GOOS != "windows" {
		candidates = []string{
			"/usr/sbin/nginx",
			"/usr/local/nginx/sbin/nginx",
			"/opt/homebrew/bin/nginx",
			"/usr/local/bin/nginx",
		}
	}

	for _, candidate := range candidates {
		if fileExists(candidate) {
			return candidate, nil
		}
	}

	if runtime.GOOS == "windows" {
		bundledDir := filepath.Join(m.cfg.DataDir, "nginx-bin")
		bin, err := bootstrapWindowsNginx(bundledDir)
		if err == nil {
			m.logger.Info("using bundled nginx", "path", bin)
			return bin, nil
		}
	}

	return "", fmt.Errorf("nginx not found — install nginx and add it to PATH, set MASE_NGINX_BIN, or allow Mase to download it (Windows)")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func nginxPath(path string) string {
	return strings.ReplaceAll(filepath.ToSlash(path), " ", "\\ ")
}

const mimeTypes = `types {
    text/html                             html htm shtml;
    text/css                              css;
    text/xml                              xml;
    application/javascript                js;
    application/json                      json;
    image/gif                             gif;
    image/jpeg                            jpeg jpg;
    image/png                             png;
    image/svg+xml                         svg svgz;
    image/webp                            webp;
    font/woff                             woff;
    font/woff2                            woff2;
    application/octet-stream              bin exe dll;
}
`
