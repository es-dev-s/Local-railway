package model

import "time"

type AppStatus string

const (
	StatusRegistered  AppStatus = "registered"
	StatusCloning     AppStatus = "cloning"
	StatusBuilding    AppStatus = "building"
	StatusBuilt       AppStatus = "built"
	StatusBuildFailed AppStatus = "build_failed"
	StatusStarting    AppStatus = "starting"
	StatusRunning     AppStatus = "running"
	StatusStopped     AppStatus = "stopped"
	StatusCrashed     AppStatus = "crashed"
	StatusDeploying   AppStatus = "deploying"
)

type App struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	RepoURL         string            `json:"repo_url"`
	Branch          string            `json:"branch"`
	BuildCommand    string            `json:"build_command"`
	StartCommand    string            `json:"start_command"`
	Port            int               `json:"port"`
	AllocatedPort   int               `json:"allocated_port"`
	EnvVars         map[string]string `json:"env_vars"`
	Status          AppStatus         `json:"status"`
	LocalPath       string            `json:"local_path"`
	WorkingDir      string            `json:"working_dir"`
	Subdomain       string            `json:"subdomain"`
	ProxyPath       string            `json:"proxy_path"`
	ProxyURL        string            `json:"proxy_url,omitempty"`
	GitHubToken     string            `json:"github_token,omitempty"`
	AutoRedeploy    bool              `json:"auto_redeploy"`
	PollIntervalSec int               `json:"poll_interval_sec"`
	LastRemoteSHA   string            `json:"last_remote_sha,omitempty"`
	LastError       string            `json:"last_error,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

type CreateAppRequest struct {
	Name            string            `json:"name"`
	RepoURL         string            `json:"repo_url"`
	Branch          string            `json:"branch"`
	BuildCommand    string            `json:"build_command"`
	StartCommand    string            `json:"start_command"`
	Port            int               `json:"port"`
	EnvVars         map[string]string `json:"env_vars"`
	WorkingDir      string            `json:"working_dir"`
	GitHubToken     string            `json:"github_token"`
	AutoRedeploy    bool              `json:"auto_redeploy"`
	AutoDeploy      bool              `json:"auto_deploy"`
	PollIntervalSec int               `json:"poll_interval_sec"`
}

type UpdateEnvRequest struct {
	EnvVars map[string]string `json:"env_vars"`
}

type DeployStep struct {
	Step    string `json:"step"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type DeployProgress struct {
	AppID  string       `json:"app_id"`
	Steps  []DeployStep `json:"steps"`
	Status string       `json:"status"`
}

type LogLine struct {
	Timestamp time.Time `json:"timestamp"`
	Stream    string    `json:"stream"`
	Message   string    `json:"message"`
}

func DefaultBranch(branch string) string {
	if branch == "" {
		return "main"
	}
	return branch
}

func DefaultPollInterval(seconds int) int {
	if seconds <= 0 {
		return 60
	}
	return seconds
}
