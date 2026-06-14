package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mase/mase-server/internal/model"
)

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

var portFlagPattern = regexp.MustCompile(`(?:^|\s)(?:-p|--port)(?:=|\s+)(\d+)(?:\s|$)`)

func readPackageJSON(root string) (*packageJSON, bool) {
	pkgPath := filepath.Join(root, "package.json")
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		return nil, false
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, false
	}
	return &pkg, true
}

func hasNextDependency(pkg *packageJSON) bool {
	if pkg == nil {
		return false
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
		if _, ok := deps["next"]; ok {
			return true
		}
	}
	return false
}

func npmStartScript(root string) string {
	pkg, ok := readPackageJSON(root)
	if !ok {
		return ""
	}
	return pkg.Scripts["start"]
}

func isNextJSApp(root string) bool {
	pkg, ok := readPackageJSON(root)
	if !ok {
		return false
	}
	start := pkg.Scripts["start"]
	return hasNextDependency(pkg) || strings.Contains(start, "next start")
}

func isVitePreviewApp(root string) bool {
	pkg, ok := readPackageJSON(root)
	if !ok {
		return false
	}
	start := pkg.Scripts["start"]
	if strings.Contains(start, "vite preview") {
		return true
	}
	if _, ok := pkg.Scripts["preview"]; ok && start == "npm run preview" {
		return true
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
		if _, ok := deps["vite"]; ok {
			if strings.Contains(start, "preview") {
				return true
			}
		}
	}
	return false
}

// EffectiveStartCommand returns the shell command that binds to the allocated port.
// npm scripts often hardcode -p 4782 etc.; bypass them when we can run the runtime directly.
func EffectiveStartCommand(app *model.App, port int) string {
	root := resolveWorkDir(app)
	if root == "" {
		if app.StartCommand != "" {
			return app.StartCommand
		}
		return "npm start"
	}

	if isNextJSApp(root) {
		return fmt.Sprintf("npx next start --hostname 0.0.0.0 -p %d", port)
	}

	startScript := npmStartScript(root)
	if isVitePreviewApp(root) || strings.Contains(startScript, "vite preview") {
		return fmt.Sprintf("npx vite preview --host 0.0.0.0 --port %d", port)
	}

	cmd := app.StartCommand
	if cmd == "" {
		_, cmd = DetectNPMCommands(root)
	}

	// npm start with a script that hardcodes a port flag — append override after --
	if strings.HasPrefix(cmd, "npm ") && portFlagPattern.MatchString(startScript) {
		return fmt.Sprintf("%s -- -p %d", cmd, port)
	}

	return cmd
}

func DetectNPMCommands(root string) (buildCommand, startCommand string) {
	pkg, ok := readPackageJSON(root)
	if !ok {
		return "", "npm start"
	}

	if _, ok := pkg.Scripts["build"]; ok {
		buildCommand = "npm run build"
	}

	switch {
	case isNextJSApp(root):
		startCommand = "npx next start --hostname 0.0.0.0"
	case pkg.Scripts["start"] != "":
		startCommand = "npm start"
	case pkg.Scripts["dev"] != "":
		startCommand = "npm run dev"
	default:
		startCommand = "npm start"
	}

	return buildCommand, startCommand
}

func ResolveCommands(app *model.App) {
	root := app.LocalPath
	if root == "" {
		return
	}
	if app.WorkingDir != "" {
		root = resolveWorkDir(app)
	}

	detectedBuild, detectedStart := DetectNPMCommands(root)
	if app.BuildCommand == "" {
		app.BuildCommand = detectedBuild
	}

	// Always normalize Next.js / vite preview starts so redeploys pick up the fix.
	if isNextJSApp(root) || isVitePreviewApp(root) {
		app.StartCommand = detectedStart
		return
	}

	if app.StartCommand == "" {
		app.StartCommand = detectedStart
	}
}
