package proxy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (m *NginxManager) testConfig() error {
	cmd := exec.Command(m.bin, "-p", m.cfg.NginxDir, "-c", m.mainConfigPath(), "-t")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("nginx config test failed: %s: %w", strings.TrimSpace(string(output)), err)
	}
	return nil
}

func (m *NginxManager) removeStalePID() error {
	pidPath := filepath.Join(m.cfg.NginxDir, "nginx.pid")
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return err
	}
	var pid int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err != nil {
		_ = os.Remove(pidPath)
		return nil
	}
	if !processAlive(pid) {
		_ = os.Remove(pidPath)
	}
	return nil
}

func (m *NginxManager) refreshMainConfig() error {
	return m.writeMainConfig()
}

func (m *NginxManager) ensureRunning(ctx context.Context) error {
	if err := m.refreshMainConfig(); err != nil {
		return err
	}
	if err := m.testConfig(); err != nil {
		return err
	}

	_ = m.removeStalePID()

	if m.isListening(m.probeAddr()) {
		return m.reload()
	}

	if err := m.startNginx(ctx); err != nil {
		return err
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if m.isListening(m.probeAddr()) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("nginx did not start listening on %s — check %s", m.probeAddr(), filepath.Join(m.cfg.NginxDir, "logs", "error.log"))
}

func (m *NginxManager) reload() error {
	if err := m.refreshMainConfig(); err != nil {
		return err
	}
	if err := m.testConfig(); err != nil {
		return err
	}
	if err := m.signal("reload"); err != nil {
		_ = m.removeStalePID()
		return m.startNginxFresh()
	}
	return nil
}

func (m *NginxManager) startNginxFresh() error {
	_ = m.removeStalePID()
	if err := m.startNginx(context.Background()); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if m.isListening(m.probeAddr()) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("nginx failed to start after reload")
}
