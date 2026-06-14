package handler

import (
	"net/http"

	"github.com/mase/mase-server/internal/model"
	"github.com/mase/mase-server/internal/service"
)

type AppsHandler struct {
	manager *service.Manager
}

func NewAppsHandler(manager *service.Manager) *AppsHandler {
	return &AppsHandler{manager: manager}
}

func (h *AppsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/apps", h.listApps)
	mux.HandleFunc("POST /api/v1/apps", h.createApp)
	mux.HandleFunc("GET /api/v1/apps/{id}", h.getApp)
	mux.HandleFunc("DELETE /api/v1/apps/{id}", h.deleteApp)
	mux.HandleFunc("PATCH /api/v1/apps/{id}/env", h.updateEnv)
	mux.HandleFunc("POST /api/v1/apps/{id}/clone", h.cloneApp)
	mux.HandleFunc("POST /api/v1/apps/{id}/build", h.buildApp)
	mux.HandleFunc("POST /api/v1/apps/{id}/start", h.startApp)
	mux.HandleFunc("POST /api/v1/apps/{id}/stop", h.stopApp)
	mux.HandleFunc("POST /api/v1/apps/{id}/deploy", h.deployApp)
	mux.HandleFunc("GET /api/v1/apps/{id}/logs", h.getLogs)
}

func sanitizeApp(app *model.App, manager *service.Manager) {
	app.GitHubToken = ""
	app.ProxyURL = manager.ProxyURL(app)
}

func (h *AppsHandler) listApps(w http.ResponseWriter, r *http.Request) {
	apps, err := h.manager.ListApps(r.Context())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if apps == nil {
		apps = []model.App{}
	}
	for i := range apps {
		sanitizeApp(&apps[i], h.manager)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func (h *AppsHandler) createApp(w http.ResponseWriter, r *http.Request) {
	var req model.CreateAppRequest
	if err := DecodeJSON(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	app, err := h.manager.CreateApp(r.Context(), req)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusCreated, app)
}

func (h *AppsHandler) getApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, err := h.manager.GetApp(r.Context(), id)
	if err != nil {
		WriteError(w, http.StatusNotFound, "app not found")
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusOK, app)
}

func (h *AppsHandler) deleteApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.manager.DeleteApp(r.Context(), id); err != nil {
		WriteError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AppsHandler) updateEnv(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req model.UpdateEnvRequest
	if err := DecodeJSON(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	app, err := h.manager.UpdateEnvVars(r.Context(), id, req.EnvVars)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusOK, app)
}

func (h *AppsHandler) cloneApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, err := h.manager.CloneApp(r.Context(), id)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusOK, app)
}

func (h *AppsHandler) buildApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, err := h.manager.BuildApp(r.Context(), id)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusOK, app)
}

func (h *AppsHandler) startApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, err := h.manager.StartApp(r.Context(), id)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusOK, app)
}

func (h *AppsHandler) stopApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, err := h.manager.StopApp(r.Context(), id)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sanitizeApp(app, h.manager)
	WriteJSON(w, http.StatusOK, app)
}

func (h *AppsHandler) deployApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	progress, err := h.manager.DeployApp(r.Context(), id)
	if err != nil {
		WriteJSON(w, http.StatusBadRequest, progress)
		return
	}
	WriteJSON(w, http.StatusOK, progress)
}

func (h *AppsHandler) getLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.manager.GetApp(r.Context(), id); err != nil {
		WriteError(w, http.StatusNotFound, "app not found")
		return
	}
	lines := h.manager.Logs().ForApp(id).Snapshot()
	if lines == nil {
		lines = []model.LogLine{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"logs": lines})
}
