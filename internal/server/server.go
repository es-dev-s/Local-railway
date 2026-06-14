package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mase/mase-server/internal/certs"
	"github.com/mase/mase-server/internal/config"
	"github.com/mase/mase-server/internal/handler"
	"github.com/mase/mase-server/internal/middleware"
	"github.com/mase/mase-server/internal/preflight"
	"github.com/mase/mase-server/internal/proxy"
	"github.com/mase/mase-server/internal/service"
	"github.com/mase/mase-server/internal/store"
)

type Server struct {
	cfg     config.Config
	http    *http.Server
	logger  *slog.Logger
	manager *service.Manager
	nginx   *proxy.NginxManager
	store   *store.Store
}

func New(cfg config.Config, logger *slog.Logger) (*Server, error) {
	if result, err := preflight.Run(cfg); err != nil {
		return nil, err
	} else {
		for _, warning := range result.Warnings {
			logger.Warn(warning)
		}
	}

	for _, dir := range []string{cfg.DataDir, cfg.AppsDir, cfg.LogsDir, cfg.NginxDir, cfg.CertDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create dir %s: %w", dir, err)
		}
	}

	if cfg.TLSEnabled {
		if err := certs.NewManager(cfg, logger).Ensure(); err != nil {
			return nil, fmt.Errorf("tls certificates: %w", err)
		}
	}

	nginx, err := proxy.NewNginxManager(cfg, logger)
	if err != nil {
		return nil, err
	}

	st, err := store.Open(filepath.Join(cfg.DataDir, "mase.db"))
	if err != nil {
		return nil, err
	}

	manager := service.NewManager(cfg, st, nginx)
	if err := manager.Bootstrap(context.Background()); err != nil {
		_ = st.Close()
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handler.Health(cfg, nginx))
	mux.HandleFunc("GET /api/v1/health", handler.Health(cfg, nginx))

	handler.NewAppsHandler(manager).Register(mux)
	handler.NewLogsWSHandler(manager).Register(mux)
	handler.NewDeployWSHandler(manager).Register(mux)

	return &Server{
		cfg:     cfg,
		manager: manager,
		nginx:   nginx,
		store:   st,
		http: &http.Server{
			Addr:              cfg.APIAddr(),
			Handler:           middleware.CORS(mux),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       0,
			WriteTimeout:      0,
			IdleTimeout:       120 * time.Second,
		},
		logger: logger,
	}, nil
}

func (s *Server) Start() error {
	if err := s.nginx.Start(context.Background()); err != nil {
		return err
	}

	s.logger.Info("starting mase-server",
		"api_addr", s.cfg.APIAddr(),
		"proxy_addr", s.cfg.ProxyAddr(),
		"public_domain", s.cfg.PublicDomain,
		"proxy_tls", s.cfg.TLSEnabled,
		"standard_ports", s.cfg.TLSStandardPorts,
		"proxy_engine", "nginx",
		"data_dir", s.cfg.DataDir,
	)
	if err := s.http.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("listen and serve: %w", err)
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down mase-server")
	s.manager.Shutdown(ctx)
	s.nginx.Stop()
	if err := s.http.Shutdown(ctx); err != nil {
		return err
	}
	return s.store.Close()
}
