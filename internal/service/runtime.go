package service

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mase/mase-server/internal/config"
	"github.com/mase/mase-server/internal/model"
)

type RuntimeProcess struct {
	Cmd *exec.Cmd
}

type RuntimeManager struct {
	cfg    config.Config
	logs   *LogManager
	mu     sync.Mutex
	procs  map[string]*RuntimeProcess
	onExit func(appID string, err error)
}

func NewRuntimeManager(cfg config.Config, logs *LogManager) *RuntimeManager {
	return &RuntimeManager{
		cfg:   cfg,
		logs:  logs,
		procs: make(map[string]*RuntimeProcess),
	}
}

func (r *RuntimeManager) SetOnExit(fn func(appID string, err error)) {
	r.onExit = fn
}

func (r *RuntimeManager) IsRunning(appID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.procs[appID]
	return ok
}

func resolveWorkDir(app *model.App) string {
	if app.WorkingDir == "" {
		return app.LocalPath
	}
	if filepath.IsAbs(app.WorkingDir) {
		return app.WorkingDir
	}
	return filepath.Join(app.LocalPath, app.WorkingDir)
}

func (r *RuntimeManager) Start(ctx context.Context, app *model.App, port int, env map[string]string) error {
	if app.StartCommand == "" {
		return fmt.Errorf("start command is required")
	}

	r.mu.Lock()
	if _, exists := r.procs[app.ID]; exists {
		r.mu.Unlock()
		return fmt.Errorf("app already running")
	}
	r.mu.Unlock()

	workDir := resolveWorkDir(app)
	if workDir == "" {
		return fmt.Errorf("working directory is not set")
	}

	startCmd := EffectiveStartCommand(app, port)
	cmd := shellCommand(startCmd, workDir)
	cmd.Dir = workDir
	cmd.Env = buildEnv(os.Environ(), env, port)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	logFile, err := r.openLogFile(app.ID)
	if err != nil {
		return err
	}

	buf := r.logs.ForApp(app.ID)
	buf.Append("system", fmt.Sprintf("starting app on port %d", port))
	if startCmd != app.StartCommand {
		buf.Append("system", fmt.Sprintf("start command: %s", startCmd))
	}

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return err
	}

	r.mu.Lock()
	r.procs[app.ID] = &RuntimeProcess{Cmd: cmd}
	r.mu.Unlock()

	go r.pipeOutput(app.ID, "stdout", stdout, buf, logFile)
	go r.pipeOutput(app.ID, "stderr", stderr, buf, logFile)
	go r.wait(app.ID, cmd, logFile)

	return nil
}

func (r *RuntimeManager) Stop(appID string) error {
	r.mu.Lock()
	proc, ok := r.procs[appID]
	r.mu.Unlock()
	if !ok {
		return nil
	}

	if proc.Cmd.Process != nil {
		_ = proc.Cmd.Process.Kill()
	}

	done := make(chan struct{})
	go func() {
		_ = proc.Cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		if proc.Cmd.Process != nil {
			_ = proc.Cmd.Process.Kill()
		}
	}

	r.mu.Lock()
	delete(r.procs, appID)
	r.mu.Unlock()

	r.logs.ForApp(appID).Append("system", "process stopped")
	return nil
}

func (r *RuntimeManager) wait(appID string, cmd *exec.Cmd, logFile *os.File) {
	err := cmd.Wait()
	if logFile != nil {
		_ = logFile.Close()
	}

	r.mu.Lock()
	delete(r.procs, appID)
	onExit := r.onExit
	r.mu.Unlock()

	buf := r.logs.ForApp(appID)
	if err != nil {
		buf.Append("system", fmt.Sprintf("process exited with error: %v", err))
	} else {
		buf.Append("system", "process exited")
	}

	if onExit != nil {
		onExit(appID, err)
	}
}

func (r *RuntimeManager) pipeOutput(appID, stream string, reader io.Reader, buf *LogBuffer, logFile *os.File) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := scanner.Text()
		buf.Append(stream, line)
		if logFile != nil {
			_, _ = fmt.Fprintf(logFile, "[%s] %s\n", stream, line)
		}
	}
}

func (r *RuntimeManager) openLogFile(appID string) (*os.File, error) {
	if err := os.MkdirAll(r.cfg.LogsDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(r.cfg.LogsDir, appID+".log")
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

func shellCommand(command, dir string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("cmd", "/C", command)
	}
	return exec.Command("sh", "-c", command)
}

func buildEnv(base []string, envVars map[string]string, port int) []string {
	merged := map[string]string{}
	for key, value := range envVars {
		merged[key] = value
	}
	if port > 0 {
		merged["PORT"] = strconv.Itoa(port)
	}
	return processEnv(base, merged)
}

func RunBuild(ctx context.Context, app *model.App, logs *LogManager, env map[string]string) error {
	if app.BuildCommand == "" {
		return nil
	}

	workDir := resolveWorkDir(app)

	cmd := shellCommand(app.BuildCommand, workDir)
	cmd.Dir = workDir
	cmd.Env = buildEnv(os.Environ(), env, app.AllocatedPort)

	buf := logs.ForApp(app.ID)
	buf.Append("system", "starting build")

	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()

	if err := cmd.Start(); err != nil {
		return err
	}

	go pipeBuildOutput(stdout, "stdout", buf)
	go pipeBuildOutput(stderr, "stderr", buf)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return ctx.Err()
	case err := <-done:
		if err != nil {
			return fmt.Errorf("build failed: %w", err)
		}
		buf.Append("system", "build completed")
		return nil
	}
}

func pipeBuildOutput(reader io.Reader, stream string, buf *LogBuffer) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		buf.Append(stream, scanner.Text())
	}
}

func CloneOrPull(ctx context.Context, app *model.App, cfg config.Config) error {
	if app.LocalPath == "" {
		return fmt.Errorf("local path is not set")
	}

	if _, err := os.Stat(filepath.Join(app.LocalPath, ".git")); err == nil {
		return gitPull(ctx, app, cfg)
	}

	if err := os.MkdirAll(filepath.Dir(app.LocalPath), 0o755); err != nil {
		return err
	}

	args := []string{"clone", "--branch", app.Branch, "--single-branch", authRepoURL(app.RepoURL, app.GitHubToken), app.LocalPath}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = gitEnv(app.GitHubToken)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git clone failed: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func gitPull(ctx context.Context, app *model.App, cfg config.Config) error {
	fetch := exec.CommandContext(ctx, "git", "-C", app.LocalPath, "fetch", "origin", app.Branch)
	fetch.Env = gitEnv(app.GitHubToken)
	if out, err := fetch.CombinedOutput(); err != nil {
		return fmt.Errorf("git fetch failed: %s: %w", strings.TrimSpace(string(out)), err)
	}

	reset := exec.CommandContext(ctx, "git", "-C", app.LocalPath, "reset", "--hard", "origin/"+app.Branch)
	reset.Env = gitEnv(app.GitHubToken)
	if out, err := reset.CombinedOutput(); err != nil {
		return fmt.Errorf("git reset failed: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func RemoteHEAD(ctx context.Context, app *model.App) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-remote", authRepoURL(app.RepoURL, app.GitHubToken), "refs/heads/"+app.Branch)
	cmd.Env = gitEnv(app.GitHubToken)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return "", fmt.Errorf("empty ls-remote response")
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", fmt.Errorf("invalid ls-remote response")
	}
	return fields[0], nil
}

func LocalHEAD(ctx context.Context, app *model.App) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", app.LocalPath, "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitEnv(token string) []string {
	env := os.Environ()
	if token != "" {
		env = append(env, "GIT_TERMINAL_PROMPT=0")
	}
	return env
}

func authRepoURL(repoURL, token string) string {
	if token == "" || strings.HasPrefix(repoURL, "git@") {
		return repoURL
	}
	parsed, err := url.Parse(repoURL)
	if err != nil {
		return repoURL
	}
	parsed.User = url.UserPassword("x-access-token", token)
	return parsed.String()
}
