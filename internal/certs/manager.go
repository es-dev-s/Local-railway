package certs

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mase/mase-server/internal/config"
)

type Manager struct {
	cfg    config.Config
	logger *slog.Logger
}

func NewManager(cfg config.Config, logger *slog.Logger) *Manager {
	return &Manager{cfg: cfg, logger: logger}
}

func (m *Manager) Ensure() error {
	if !m.cfg.TLSEnabled {
		return nil
	}

	if err := os.MkdirAll(m.cfg.CertDir, 0o755); err != nil {
		return err
	}

	if m.certsValid() && m.domainsMatch() {
		m.logger.Info("using existing TLS certificate", "cert", m.cfg.CertFile())
		return nil
	}

	_ = os.Remove(m.cfg.CertFile())
	_ = os.Remove(m.cfg.KeyFile())

	if mkcert, err := m.resolveMkcert(); err == nil {
		if err := m.generateWithMkcert(mkcert); err == nil {
			_ = m.saveDomainsSnapshot()
			m.logger.Info("TLS certificate generated with mkcert", "cert", m.cfg.CertFile(), "domains", m.cfg.TLSDomains)
			return nil
		}
		m.logger.Warn("mkcert generation failed, trying fallback", "error", err)
	}

	if !m.cfg.AllowSelfSignedTLS {
		return fmt.Errorf("mkcert not available and self-signed fallback is disabled — install mkcert: https://github.com/FiloSottile/mkcert")
	}

	if err := m.generateSelfSigned(); err != nil {
		return err
	}
	_ = m.saveDomainsSnapshot()
	m.logger.Warn(
		"using self-signed TLS certificate — browsers will warn unless you trust it",
		"cert", m.cfg.CertFile(),
		"tip", "install mkcert for trusted local HTTPS: https://github.com/FiloSottile/mkcert",
	)
	return nil
}

func (m *Manager) certsValid() bool {
	certPath := m.cfg.CertFile()
	keyPath := m.cfg.KeyFile()
	if !fileExists(certPath) || !fileExists(keyPath) {
		return false
	}

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	return time.Now().Before(cert.NotAfter.Add(-24 * time.Hour))
}

func (m *Manager) domainsSnapshotPath() string {
	return filepath.Join(m.cfg.CertDir, "domains.snapshot")
}

func (m *Manager) domainsMatch() bool {
	stored, err := os.ReadFile(m.domainsSnapshotPath())
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(stored)) == strings.Join(m.cfg.TLSDomains, ",")
}

func (m *Manager) saveDomainsSnapshot() error {
	return os.WriteFile(m.domainsSnapshotPath(), []byte(strings.Join(m.cfg.TLSDomains, ",")), 0o644)
}

func (m *Manager) generateWithMkcert(mkcert string) error {
	if m.cfg.TLSInstallCA {
		install := exec.Command(mkcert, "-install")
		if out, err := install.CombinedOutput(); err != nil {
			m.logger.Warn("mkcert -install failed", "output", strings.TrimSpace(string(out)), "error", err)
		}
	}

	args := []string{
		"-cert-file", m.cfg.CertFile(),
		"-key-file", m.cfg.KeyFile(),
	}
	args = append(args, m.cfg.TLSDomains...)

	cmd := exec.Command(mkcert, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), err)
	}
	return nil
}

func (m *Manager) resolveMkcert() (string, error) {
	if m.cfg.MkcertBin != "" {
		if fileExists(m.cfg.MkcertBin) {
			return m.cfg.MkcertBin, nil
		}
		return "", fmt.Errorf("MASE_MKCERT_BIN not found")
	}
	return exec.LookPath("mkcert")
}

func (m *Manager) generateSelfSigned() error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{Organization: []string{"Mase Local Platform"}, CommonName: "Mase Local CA"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	for _, domain := range m.cfg.TLSDomains {
		if ip := net.ParseIP(domain); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
			continue
		}
		template.DNSNames = append(template.DNSNames, strings.TrimPrefix(domain, "*."))
		if strings.HasPrefix(domain, "*.") {
			template.DNSNames = append(template.DNSNames, domain)
		}
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}

	certOut, err := os.OpenFile(m.cfg.CertFile(), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer certOut.Close()
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		return err
	}

	keyOut, err := os.OpenFile(m.cfg.KeyFile(), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer keyOut.Close()

	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	return pem.Encode(keyOut, &pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes})
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
