package preflight

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/mase/mase-server/internal/config"
)

type Result struct {
	Warnings []string
}

func Run(cfg config.Config) (*Result, error) {
	var warnings []string

	for _, tool := range []string{"git", "node", "npm"} {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, fmt.Errorf("%s is not installed or not in PATH — required for deployments", tool)
		}
	}

	if _, err := exec.LookPath("nginx"); err != nil {
		if cfg.NginxBin == "" {
			return nil, fmt.Errorf("nginx is not installed — run: sudo apt install nginx (or set MASE_NGINX_BIN)")
		}
		if _, err := os.Stat(cfg.NginxBin); err != nil {
			return nil, fmt.Errorf("MASE_NGINX_BIN not found: %s", cfg.NginxBin)
		}
	}

	if cfg.PublicDomain == "" {
		warnings = append(warnings, "MASE_PUBLIC_DOMAIN is not set — apps will not get production subdomain URLs")
	}

	if cfg.TLSEnabled && cfg.TLSStandardPorts {
		for _, port := range []int{cfg.ProxyPort, cfg.TLSProxyPort} {
			if inUse, owner := portOwner(port); inUse {
				if isSystemNginx(owner) {
					warnings = append(warnings, fmt.Sprintf(
						"port %d is used by system nginx (pid %d) — stop it before starting Mase: sudo systemctl stop nginx",
						port, owner,
					))
				} else if owner > 0 && !isMaseNginx(owner, cfg) {
					return nil, fmt.Errorf("port %d is already in use (pid %d) — free it before starting Mase", port, owner)
				}
			}
		}
	}

	if cfg.PublicDomain != "" && cfg.APIHost == "127.0.0.1" {
		warnings = append(warnings, "MASE_HOST is 127.0.0.1 — remote desktop app cannot reach API; set MASE_HOST=0.0.0.0 on the server")
	}

	return &Result{Warnings: warnings}, nil
}

func portOwner(port int) (bool, int) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", port)), 300*time.Millisecond)
	if err != nil {
		return false, 0
	}
	_ = conn.Close()
	if runtime.GOOS == "windows" {
		return true, 0
	}
	out, err := exec.Command("ss", "-ltnp", fmt.Sprintf("sport = :%d", port)).CombinedOutput()
	if err != nil {
		return true, 0
	}
	line := string(out)
	if idx := strings.Index(line, "pid="); idx >= 0 {
		var pid int
		_, _ = fmt.Sscanf(line[idx+4:], "%d", &pid)
		return true, pid
	}
	return true, 0
}

func isSystemNginx(pid int) bool {
	if pid <= 0 || runtime.GOOS == "windows" {
		return false
	}
 exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return false
	}
	return strings.Contains(exe, "nginx")
}

func isMaseNginx(pid int, cfg config.Config) bool {
	if pid <= 0 || runtime.GOOS == "windows" {
		return false
	}
 cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	parts := strings.Split(string(cmdline), "\x00")
	for _, part := range parts {
		if strings.Contains(part, cfg.NginxDir) {
			return true
		}
	}
	return false
}
