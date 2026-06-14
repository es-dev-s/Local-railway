package service

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mase/mase-server/internal/model"
)

var installSubdirs = []string{"client", "server", "frontend", "backend", "web", "api"}

func RunInstall(ctx context.Context, app *model.App, logs *LogManager, env map[string]string) error {
	root := app.LocalPath
	if root == "" {
		return fmt.Errorf("local path is not set")
	}

	buf := logs.ForApp(app.ID)
	buf.Append("system", "installing dependencies")

	if fileExists(filepath.Join(root, "package.json")) {
		if err := runLoggedCommand(ctx, "npm install --include=dev", root, env, buf); err != nil {
			return fmt.Errorf("npm install failed: %w", err)
		}
	}

	for _, sub := range installSubdirs {
		subPkg := filepath.Join(root, sub, "package.json")
		if !fileExists(subPkg) {
			continue
		}
		cmd := fmt.Sprintf("npm install --include=dev --prefix %s", sub)
		if err := runLoggedCommand(ctx, cmd, root, env, buf); err != nil {
			return fmt.Errorf("npm install in %s failed: %w", sub, err)
		}
	}

	buf.Append("system", "dependencies installed")
	return nil
}

func runLoggedCommand(
	ctx context.Context,
	command string,
	dir string,
	env map[string]string,
	buf *LogBuffer,
) error {
	cmd := shellCommand(command, dir)
	cmd.Dir = dir
	cmd.Env = buildEnv(os.Environ(), env, 0)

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
		return err
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func pipeCommandOutput(reader io.Reader, stream string, buf *LogBuffer) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		buf.Append(stream, scanner.Text())
	}
}
