package server

import (
	"bufio"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/coder/websocket"
	"github.com/scolastico-dev/one-man-office/internal/api"
)

func TestUIBrowserTunnelHTTPAndTLS(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run(map[bool]string{false: "http", true: "https"}[secure], func(t *testing.T) {
			upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("board credentials leaked")
				}
				w.Header().Set("Location", "https://other.example/next")
				io.WriteString(w, "core target "+r.URL.RequestURI())
			}))
			if secure {
				upstream.StartTLS()
			} else {
				upstream.Start()
			}
			defer upstream.Close()
			s := newTestServer(t)
			b := newBrowser(t, s)
			u, _ := url.Parse(upstream.URL)
			ws, res, err := websocket.Dial(t.Context(), b.srv.URL+"/api/ui/browser/tunnel?target="+url.QueryEscape(u.Host), &websocket.DialOptions{HTTPHeader: tunnelHeaders(s), Subprotocols: []string{"ui.browser.tunnel.v1"}})
			if err != nil {
				t.Fatalf("handshake: %v (%v)", err, res)
			}
			defer ws.CloseNow()
			conn := websocket.NetConn(t.Context(), ws, websocket.MessageBinary)
			if secure {
				pool := upstream.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
				conn = tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: "example.com"})
			}
			response := tunnelRequest(t, conn, bufio.NewReader(conn), "GET /asset?q=a%2Fb HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n")
			body, err := io.ReadAll(response.Body)
			if err != nil || string(body) != "core target /asset?q=a%2Fb" || response.Header.Get("Location") != "https://other.example/next" {
				t.Fatalf("response: %q %v %v", body, response.Header, err)
			}
		})
	}
}

func TestUIBrowserTunnelAccessAndValidation(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	for _, tc := range []struct {
		query, header, value, protocol string
		status                         int
	}{
		{"target=localhost%3A3000", "Authorization", "", "ui.browser.tunnel.v1", 401},
		{"target=localhost%3A3000", "Origin", b.srv.URL, "ui.browser.tunnel.v1", 403},
		{"target=localhost%3A3000", "", "", "unknown", 400},
		{"", "", "", "ui.browser.tunnel.v1", 400},
		{"target=localhost%3A0", "", "", "ui.browser.tunnel.v1", 400},
		{"target=localhost%3A65536", "", "", "ui.browser.tunnel.v1", 400},
		{"target=http%3A%2F%2Fexample.com", "", "", "ui.browser.tunnel.v1", 400},
		{"target=user%40example.com%3A80", "", "", "ui.browser.tunnel.v1", 400},
		{"target=localhost%3A80&target=other%3A80", "", "", "ui.browser.tunnel.v1", 400},
	} {
		h := tunnelHeaders(s)
		if tc.header != "" {
			h.Set(tc.header, tc.value)
		}
		ws, res, err := websocket.Dial(t.Context(), b.srv.URL+"/api/ui/browser/tunnel?"+tc.query, &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{tc.protocol}})
		if ws != nil {
			ws.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != tc.status {
			t.Fatalf("%+v: %v %v", tc, err, res)
		}
	}
	session := liveSession(t, s, api.RoleDeveloper)
	s.agent(t, session.ID).fails(403, api.CodeForbidden, "GET", "/api/ui/browser/tunnel?target=localhost:3000", nil)
}
