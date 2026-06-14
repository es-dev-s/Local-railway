package handler

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mase/mase-server/internal/service"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type LogsWSHandler struct {
	manager *service.Manager
}

func NewLogsWSHandler(manager *service.Manager) *LogsWSHandler {
	return &LogsWSHandler{manager: manager}
}

func (h *LogsWSHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/apps/{id}/logs/ws", h.streamLogs)
}

func (h *LogsWSHandler) streamLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.manager.GetApp(r.Context(), id); err != nil {
		WriteError(w, http.StatusNotFound, "app not found")
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	buf := h.manager.Logs().ForApp(id)
	for _, line := range buf.Snapshot() {
		_ = conn.WriteJSON(line)
	}

	events, cancel := buf.Subscribe()
	defer cancel()

	for {
		select {
		case line, ok := <-events:
			if !ok {
				return
			}
			if err := conn.WriteJSON(line); err != nil {
				return
			}
		case <-time.After(30 * time.Second):
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

type DeployWSHandler struct {
	manager *service.Manager
}

func NewDeployWSHandler(manager *service.Manager) *DeployWSHandler {
	return &DeployWSHandler{manager: manager}
}

func (h *DeployWSHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/apps/{id}/deploy/ws", h.streamDeploy)
}

func (h *DeployWSHandler) streamDeploy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	progress, err := h.manager.DeployApp(r.Context(), id)
	payload, _ := json.Marshal(progress)
	_ = conn.WriteMessage(websocket.TextMessage, payload)
	if err != nil {
		return
	}
}
