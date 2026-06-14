package service

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mase/mase-server/internal/config"
	"github.com/mase/mase-server/internal/domain"
	"github.com/mase/mase-server/internal/model"
	"github.com/mase/mase-server/internal/proxy"
	"github.com/mase/mase-server/internal/store"
)

type Manager struct {
	cfg      config.Config
	store    *store.Store
	nginx    *proxy.NginxManager
	ports    *PortAllocator
	logs     *LogManager
	runtime  *RuntimeManager
	deployMu sync.Map
	pollStop map[string]chan struct{}
	pollMu   sync.Mutex
}

func NewManager(cfg config.Config, st *store.Store, nginx *proxy.NginxManager) *Manager {
	logs := NewLogManager()
	runtime := NewRuntimeManager(cfg, logs)
	m := &Manager{
		cfg:      cfg,
		store:    st,
		nginx:    nginx,
		ports:    NewPortAllocator(cfg.PortRangeMin, cfg.PortRangeMax),
		logs:     logs,
		runtime:  runtime,
		pollStop: make(map[string]chan struct{}),
	}
	runtime.SetOnExit(m.handleProcessExit)
	return m
}

func (m *Manager) Config() config.Config {
	return m.cfg
}

func (m *Manager) Logs() *LogManager {
	return m.logs
}

func (m *Manager) CreateApp(ctx context.Context, req model.CreateAppRequest) (*model.App, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("name is required")
	}
	if strings.TrimSpace(req.RepoURL) == "" {
		return nil, fmt.Errorf("repo_url is required")
	}

	id := uuid.NewString()
	now := time.Now().UTC()
	subdomain := m.ensureUniqueSubdomain(ctx, domain.Slugify(req.Name), "")
	app := &model.App{
		ID:              id,
		Name:            strings.TrimSpace(req.Name),
		Subdomain:       subdomain,
		RepoURL:         strings.TrimSpace(req.RepoURL),
		Branch:          model.DefaultBranch(req.Branch),
		BuildCommand:    req.BuildCommand,
		StartCommand:    req.StartCommand,
		Port:            req.Port,
		EnvVars:         req.EnvVars,
		Status:          model.StatusRegistered,
		LocalPath:       filepath.Join(m.cfg.AppsDir, id),
		WorkingDir:      req.WorkingDir,
		ProxyPath:       "/apps/" + id,
		GitHubToken:     req.GitHubToken,
		AutoRedeploy:    req.AutoRedeploy,
		PollIntervalSec: model.DefaultPollInterval(req.PollIntervalSec),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if app.EnvVars == nil {
		app.EnvVars = map[string]string{}
	}
	if app.WorkingDir == "" {
		app.WorkingDir = app.LocalPath
	}

	if err := os.MkdirAll(m.cfg.AppsDir, 0o755); err != nil {
		return nil, err
	}
	if err := m.store.Create(ctx, app); err != nil {
		return nil, err
	}
	if app.AutoRedeploy {
		m.startPoller(app)
	}
	if req.AutoDeploy {
		app.Status = model.StatusDeploying
		_ = m.save(ctx, app)
		go func(appID string) {
			_, _ = m.DeployApp(context.Background(), appID)
		}(app.ID)
	}
	return app, nil
}

func (m *Manager) ListApps(ctx context.Context) ([]model.App, error) {
	apps, err := m.store.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range apps {
		m.syncRuntimeStatus(ctx, &apps[i])
	}
	return apps, nil
}

func (m *Manager) GetApp(ctx context.Context, id string) (*model.App, error) {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	m.syncRuntimeStatus(ctx, app)
	return app, nil
}

func (m *Manager) syncRuntimeStatus(ctx context.Context, app *model.App) {
	if app.Status == model.StatusRunning && !m.runtime.IsRunning(app.ID) {
		app.Status = model.StatusCrashed
		if app.LastError == "" {
			app.LastError = "process is not running"
		}
		_ = m.save(ctx, app)
	}
}

func (m *Manager) DeleteApp(ctx context.Context, id string) error {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return err
	}

	m.stopPoller(id)
	_ = m.runtime.Stop(id)
	_ = m.nginx.UnregisterApp(id)
	m.ports.Release(app.AllocatedPort)
	m.logs.Remove(id)

	if err := m.store.Delete(ctx, id); err != nil {
		return err
	}

	if app.LocalPath != "" {
		_ = os.RemoveAll(app.LocalPath)
	}
	return nil
}

func (m *Manager) CloneApp(ctx context.Context, id string) (*model.App, error) {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	app.Status = model.StatusCloning
	app.LastError = ""
	if err := m.save(ctx, app); err != nil {
		return nil, err
	}

	m.logs.ForApp(id).Append("system", "cloning repository")
	if err := CloneOrPull(ctx, app, m.cfg); err != nil {
		app.Status = model.StatusBuildFailed
		app.LastError = err.Error()
		_ = m.save(ctx, app)
		return app, err
	}

	app.Status = model.StatusRegistered
	return app, m.save(ctx, app)
}

func (m *Manager) BuildApp(ctx context.Context, id string) (*model.App, error) {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	app.Status = model.StatusBuilding
	app.LastError = ""
	if err := m.save(ctx, app); err != nil {
		return nil, err
	}

	env, err := syncProjectEnv(app, m.ProxyURL(app), EnvPhaseBuild, app.AllocatedPort)
	if err != nil {
		return nil, err
	}

	if err := RunBuild(ctx, app, m.logs, env); err != nil {
		app.Status = model.StatusBuildFailed
		app.LastError = err.Error()
		_ = m.save(ctx, app)
		return app, err
	}

	app.Status = model.StatusBuilt
	return app, m.save(ctx, app)
}

func (m *Manager) StartApp(ctx context.Context, id string) (*model.App, error) {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	port, err := m.ports.Reserve(id, app.AllocatedPort)
	if err != nil {
		port, err = m.ports.Reserve(id, app.Port)
	}
	if err != nil {
		app.LastError = err.Error()
		_ = m.save(ctx, app)
		return app, err
	}

	app.AllocatedPort = port
	app.Status = model.StatusStarting
	app.LastError = ""
	if err := m.save(ctx, app); err != nil {
		return nil, err
	}

	env, err := syncProjectEnv(app, m.ProxyURL(app), EnvPhaseStart, port)
	if err != nil {
		m.ports.Release(port)
		return nil, err
	}

	if err := m.runtime.Start(ctx, app, port, env); err != nil {
		app.Status = model.StatusBuildFailed
		app.LastError = err.Error()
		m.ports.Release(port)
		_ = m.save(ctx, app)
		return app, err
	}

	if err := m.verifyProcessRunning(ctx, id, app, port); err != nil {
		return app, err
	}

	app.Status = model.StatusRunning
	return app, m.save(ctx, app)
}

func (m *Manager) UpdateEnvVars(ctx context.Context, id string, envVars map[string]string) (*model.App, error) {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if envVars == nil {
		envVars = map[string]string{}
	}
	app.EnvVars = envVars
	app.LastError = ""
	if err := m.save(ctx, app); err != nil {
		return nil, err
	}

	if app.LocalPath != "" {
		phase := EnvPhaseStart
		if app.Status != model.StatusRunning {
			phase = EnvPhaseBuild
		}
		port := app.AllocatedPort
		if port == 0 {
			port = app.Port
		}
		if _, err := syncProjectEnv(app, m.ProxyURL(app), phase, port); err != nil {
			return nil, err
		}
	}

	return app, nil
}

func (m *Manager) StopApp(ctx context.Context, id string) (*model.App, error) {
	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if err := m.runtime.Stop(id); err != nil {
		return nil, err
	}

	_ = m.nginx.UnregisterApp(id)
	m.ports.Release(app.AllocatedPort)
	app.Status = model.StatusStopped
	app.LastError = ""
	return app, m.save(ctx, app)
}

func (m *Manager) DeployApp(ctx context.Context, id string) (*model.DeployProgress, error) {
	lock := m.deployLock(id)
	lock.Lock()
	defer lock.Unlock()

	progress := &model.DeployProgress{AppID: id, Status: "running"}

	app, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	app.Status = model.StatusDeploying
	app.LastError = ""
	_ = m.save(ctx, app)

	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"clone", func(c context.Context) error {
			app.Status = model.StatusCloning
			_ = m.save(c, app)
			m.logs.ForApp(id).Append("system", "cloning repository")
			if err := CloneOrPull(c, app, m.cfg); err != nil {
				return err
			}
			ResolveCommands(app)
			if app.Subdomain == "" {
				app.Subdomain = m.ensureUniqueSubdomain(c, domain.Slugify(app.Name), app.ID)
			}
			return m.save(c, app)
		}},
		{"stop", func(c context.Context) error {
			_ = m.runtime.Stop(id)
			m.ports.Release(app.AllocatedPort)
			app.Status = model.StatusStopped
			return m.save(c, app)
		}},
		{"install", func(c context.Context) error {
			env, err := syncProjectEnv(app, m.ProxyURL(app), EnvPhaseInstall, 0)
			if err != nil {
				return err
			}
			return RunInstall(c, app, m.logs, env)
		}},
		{"build", func(c context.Context) error {
			if app.BuildCommand == "" {
				m.logs.ForApp(id).Append("system", "no build step configured, skipping")
				return nil
			}
			env, err := syncProjectEnv(app, m.ProxyURL(app), EnvPhaseBuild, app.AllocatedPort)
			if err != nil {
				return err
			}
			app.Status = model.StatusBuilding
			_ = m.save(c, app)
			return RunBuild(c, app, m.logs, env)
		}},
		{"start", func(c context.Context) error {
			port, err := m.ports.Reserve(id, app.Port)
			if err != nil {
				return err
			}
			app.AllocatedPort = port
			env, err := syncProjectEnv(app, m.ProxyURL(app), EnvPhaseStart, port)
			if err != nil {
				m.ports.Release(port)
				return err
			}
			app.Status = model.StatusStarting
			_ = m.save(c, app)
			if err := m.runtime.Start(c, app, port, env); err != nil {
				m.ports.Release(port)
				return err
			}
			return m.verifyProcessRunning(c, id, app, port)
		}},
	}

	for _, step := range steps {
		progress.Steps = append(progress.Steps, model.DeployStep{Step: step.name, Status: "running"})
		if err := step.fn(ctx); err != nil {
			progress.Steps[len(progress.Steps)-1].Status = "failed"
			progress.Steps[len(progress.Steps)-1].Message = err.Error()
			progress.Status = "failed"

			app.LastError = err.Error()
			app.Status = model.StatusBuildFailed
			_ = m.save(ctx, app)
			return progress, err
		}
		progress.Steps[len(progress.Steps)-1].Status = "completed"
	}

	if sha, err := LocalHEAD(ctx, app); err == nil {
		app.LastRemoteSHA = sha
	}
	progress.Status = "completed"
	return progress, m.save(ctx, app)
}

func (m *Manager) Nginx() *proxy.NginxManager {
	return m.nginx
}

func (m *Manager) ProxyURL(app *model.App) string {
	if m.nginx != nil {
		return m.nginx.AppURL(app.ID, app.Subdomain)
	}
	return m.cfg.AppURLForID(app.ID, app.Subdomain)
}

func (m *Manager) verifyProcessRunning(ctx context.Context, id string, app *model.App, port int) error {
	if !m.runtime.IsRunning(id) {
		m.ports.Release(port)
		app.Status = model.StatusCrashed
		app.LastError = "process exited shortly after start — check logs and start command"
		_ = m.save(ctx, app)
		return fmt.Errorf("%s", app.LastError)
	}

	if err := waitForPortListening("127.0.0.1", port, 60*time.Second, func() []string {
		snap := m.logs.ForApp(id).Snapshot()
		lines := make([]string, len(snap))
		for i, line := range snap {
			lines[i] = line.Message
		}
		return lines
	}); err != nil {
		_ = m.runtime.Stop(id)
		m.ports.Release(port)
		app.Status = model.StatusCrashed
		app.LastError = err.Error()
		_ = m.save(ctx, app)
		return fmt.Errorf("%s", app.LastError)
	}

	if err := m.nginx.RegisterApp(proxy.AppRoute{
		ID:        id,
		Subdomain: app.Subdomain,
		Port:      port,
	}); err != nil {
		app.LastError = err.Error()
		_ = m.save(ctx, app)
		return err
	}

	m.logs.ForApp(id).Append("system", fmt.Sprintf("nginx proxy registered at %s", m.ProxyURL(app)))
	app.Status = model.StatusRunning
	app.LastError = ""
	return m.save(ctx, app)
}

func (m *Manager) handleProcessExit(appID string, err error) {
	ctx := context.Background()
	app, getErr := m.store.Get(ctx, appID)
	if getErr != nil {
		return
	}
	if app.Status != model.StatusRunning && app.Status != model.StatusStarting {
		return
	}

	_ = m.nginx.UnregisterApp(appID)
	m.ports.Release(app.AllocatedPort)
	if err != nil {
		app.Status = model.StatusCrashed
		app.LastError = fmt.Sprintf("process crashed: %v", err)
	} else {
		app.Status = model.StatusStopped
	}
	_ = m.save(ctx, app)
}

func (m *Manager) save(ctx context.Context, app *model.App) error {
	app.UpdatedAt = time.Now().UTC()
	return m.store.Update(ctx, app)
}

func (m *Manager) deployLock(id string) *sync.Mutex {
	actual, _ := m.deployMu.LoadOrStore(id, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

func (m *Manager) startPoller(app *model.App) {
	m.pollMu.Lock()
	defer m.pollMu.Unlock()

	if _, exists := m.pollStop[app.ID]; exists {
		return
	}

	stop := make(chan struct{})
	m.pollStop[app.ID] = stop

	go func(appID string, interval time.Duration) {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				m.pollOnce(ctx, appID)
				cancel()
			}
		}
	}(app.ID, time.Duration(app.PollIntervalSec)*time.Second)
}

func (m *Manager) stopPoller(appID string) {
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	if stop, ok := m.pollStop[appID]; ok {
		close(stop)
		delete(m.pollStop, appID)
	}
}

func (m *Manager) pollOnce(ctx context.Context, appID string) {
	app, err := m.store.Get(ctx, appID)
	if err != nil || !app.AutoRedeploy {
		return
	}

	remote, err := RemoteHEAD(ctx, app)
	if err != nil {
		m.logs.ForApp(appID).Append("system", "poll failed: "+err.Error())
		return
	}

	if app.LastRemoteSHA == "" {
		app.LastRemoteSHA = remote
		_ = m.save(ctx, app)
		return
	}

	if remote == app.LastRemoteSHA {
		return
	}

	m.logs.ForApp(appID).Append("system", "remote change detected, deploying")
	if _, err := m.DeployApp(ctx, appID); err == nil {
		app, _ = m.store.Get(ctx, appID)
		if app != nil {
			app.LastRemoteSHA = remote
			_ = m.save(ctx, app)
		}
	}
}

func (m *Manager) Bootstrap(ctx context.Context) error {
	if err := os.MkdirAll(m.cfg.DataDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(m.cfg.AppsDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(m.cfg.LogsDir, 0o755); err != nil {
		return err
	}

	apps, err := m.store.List(ctx)
	if err != nil {
		return err
	}

	routes := make([]proxy.AppRoute, 0, len(apps))
	for i := range apps {
		app := apps[i]
		if app.Subdomain == "" {
			app.Subdomain = m.ensureUniqueSubdomain(ctx, domain.Slugify(app.Name), app.ID)
			_ = m.save(ctx, &app)
		}
		if app.AllocatedPort > 0 {
			m.ports.Sync(app.ID, app.AllocatedPort)
		}
		if app.AllocatedPort > 0 && isPortListening(app.AllocatedPort) {
			routes = append(routes, proxy.AppRoute{
				ID:        app.ID,
				Subdomain: app.Subdomain,
				Port:      app.AllocatedPort,
			})
			if app.Status != model.StatusRunning {
				app.Status = model.StatusRunning
				app.LastError = ""
				_ = m.save(ctx, &app)
			}
			if app.AutoRedeploy {
				m.startPoller(&app)
			}
			continue
		}
		if app.Status == model.StatusRunning {
			app.Status = model.StatusStopped
			_ = m.save(ctx, &app)
		}
	}

	return m.nginx.SyncApps(routes)
}

func (m *Manager) ensureUniqueSubdomain(ctx context.Context, base, excludeID string) string {
	candidate := base
	for i := 0; ; i++ {
		inUse, err := m.store.SubdomainInUse(ctx, candidate, excludeID)
		if err != nil || !inUse {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i+2)
	}
}

func isPortListening(port int) bool {
	if port <= 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (m *Manager) Shutdown(ctx context.Context) {
	apps, _ := m.store.List(ctx)
	for _, app := range apps {
		m.stopPoller(app.ID)
	}
}
