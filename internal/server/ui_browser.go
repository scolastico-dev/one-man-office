package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/scolastico-dev/one-man-office/internal/api"
)

// Browser tunnels carry opaque TCP, including TLS. DNS and target connections
// belong to the core machine; outer authentication never enters that stream.
func (s *Server) browserTunnel(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		writeError(w, r, api.Errorf(api.CodeForbidden, "browser tunnels require a native client"))
		return
	}
	protocols := strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")
	if !slices.ContainsFunc(protocols, func(p string) bool { return strings.TrimSpace(p) == api.FeatureUIBrowserTunnel }) {
		writeError(w, r, api.Errorf(api.CodeBadRequest, "ui.browser.tunnel.v1 subprotocol is required"))
		return
	}
	targets := r.URL.Query()["target"]
	if len(targets) != 1 || !browserTargetValid(targets[0]) {
		writeError(w, r, api.Errorf(api.CodeBadRequest, "target must be one host and TCP port"))
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stopServer := context.AfterFunc(s.ctx, cancel)
	defer stopServer()
	target, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", targets[0])
	if err != nil {
		writeError(w, r, api.Errorf(api.CodeUnavailable, "cannot connect to browser target"))
		return
	}
	defer target.Close()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{api.FeatureUIBrowserTunnel}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	conn := &forwardTunnelConn{Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary), cancel: cancel}
	ws.SetReadLimit(forwardTunnelMessageLimit)
	stop := context.AfterFunc(ctx, func() { target.Close(); ws.CloseNow() })
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(target, conn)
		cancel()
	}()
	if _, err := io.Copy(conn, target); err == nil {
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}
	cancel()
	<-done
}

func browserTargetValid(target string) bool {
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || strings.ContainsAny(host, " /\\@?#\r\n\t%") || port == "" {
		return false
	}
	if strings.ContainsFunc(port, func(r rune) bool { return r < '0' || r > '9' }) {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 0
}
