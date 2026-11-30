package server

import (
	"net/http"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

func (s *Server) registerUI(mux *http.ServeMux) {
	s.registerRoutes(mux, []apiRoute{
		{"GET /api/ui/device", s.deviceChannel, userOnly},
		{"GET /api/ui/device/{device}/streams/{stream}", s.deviceStream, userOnly},
		{"GET /api/devices", s.listDevices, agentRead},
		{"POST /api/devices/ports/open", s.postDevicePortOpen, agentWrite},
		{"POST /api/devices/ports/close", s.postDevicePortClose, agentWrite},
		{"GET /api/devices/terminal", s.listDeviceTerminals, agentRead},
		{"POST /api/devices/terminal/open", s.postDeviceTerminalOpen, agentWrite},
		{"POST /api/devices/terminal/send", s.postDeviceTerminalSend, agentWrite},
		{"POST /api/devices/terminal/read", s.postDeviceTerminalRead, agentWrite},
		{"POST /api/devices/terminal/close", s.postDeviceTerminalClose, agentWrite},
		{"POST /api/devices/exec", s.postDeviceExec, agentWrite},
		{"GET /api/ui/browser/tunnel", s.browserTunnel, userOnly},
		{"GET /api/ui/forwards/{id}/tunnel", s.forwardTunnel, userOnly},
		{"POST /api/ui/capabilities", s.exchangeUICapabilities, userOnly},
		{"GET /api/ui/notifications", s.getUINotifications, userOnly},
	})
}

func (s *Server) exchangeUICapabilities(w http.ResponseWriter, r *http.Request) {
	var client api.UICapabilities
	if err := decode(w, r, &client); err != nil {
		writeError(w, r, err)
		return
	}
	// Client flags describe that UI only, not global server state. Unknown or
	// absent flags never prevent the client from using the features it knows.
	writeJSON(w, http.StatusOK, api.UICapabilities{Features: []string{api.FeatureUICapabilities, api.FeatureUINotificationPolling, api.FeatureUIForwardTunnel, api.FeatureUIBrowserTunnel, api.FeatureUIDevice}})
}

func (s *Server) getUINotifications(w http.ResponseWriter, r *http.Request) {
	cursor := ""
	if values, ok := r.URL.Query()["cursor"]; ok {
		if len(values) != 1 || values[0] == "" {
			writeError(w, r, api.Errorf(api.CodeBadRequest, "cursor must be given once and must not be empty"))
			return
		}
		cursor = values[0]
	}
	limit, err := strictInt(r, "limit")
	if err != nil {
		writeError(w, r, err)
		return
	}
	// Bound before converting to int, including on 32-bit platforms.
	if limit < 0 || limit > board.MaxUINotificationPage {
		limit = board.MaxUINotificationPage + 1
	}
	out, err := s.board.UserNotificationFeed(r.Context(), actorFrom(r), cursor, int(limit))
	reply(w, r, http.StatusOK, out, err)
}
