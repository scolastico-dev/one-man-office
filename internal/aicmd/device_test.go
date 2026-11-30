package aicmd

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
)

func TestDeviceCommands(t *testing.T) {
	for _, name := range []string{"device_list", "device_port_open", "device_port_close"} {
		command, ok := byTool(name)
		if !ok {
			t.Fatalf("missing CLI/MCP command %s", name)
		}
		if command.CommandLineOnly {
			t.Fatal(name)
		}
		for _, a := range audiences {
			if !command.Sees(a) {
				t.Fatalf("%s hidden from %s", name, a.Role)
			}
		}
	}
	for _, raw := range []string{`{"target":"3000"}`, `{"target":"host.local:3000","device":"laptop"}`, `{"target":"[::1]:3000"}`} {
		t.Run(raw, func(t *testing.T) {
			var got api.UIDevicePortRequest
			var path string
			client := apiclient.NewWithTransport(apiclient.HandlerTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				if r.Method == "POST" {
					if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
						t.Error(err)
					}
				}
				switch path {
				case "/api/devices":
					json.NewEncoder(w).Encode(api.UIDeviceList{Devices: []api.UIDevice{{Name: spoofText, PortMode: "manual", Forwards: []api.UIDeviceForward{{Target: api.UIDeviceTarget{Host: "localhost", Port: 3000}, Address: "127.0.0.1:45678"}}}}})
				case "/api/devices/ports/open":
					json.NewEncoder(w).Encode(api.UIDeviceForward{Target: api.UIDeviceTarget{Host: got.Host, Port: got.Port}, Address: "127.0.0.1:45678"})
				default:
					json.NewEncoder(w).Encode(map[string]any{})
				}
			})), "")
			command, _ := byTool("device_port_open")
			res, err := command.Run(context.Background(), client, proxyTestInput(command, raw, t))
			if err != nil {
				t.Fatal(err)
			}
			if got.Port != 3000 || path != "/api/devices/ports/open" || !strings.Contains(res.Text, "127.0.0.1:45678") {
				t.Fatalf("%+v %s %s", got, path, res.Text)
			}
			command, _ = byTool("device_port_close")
			if _, err = command.Run(context.Background(), client, proxyTestInput(command, raw, t)); err != nil || path != "/api/devices/ports/close" {
				t.Fatalf("close: %s %v", path, err)
			}
			command, _ = byTool("device_list")
			res, err = command.Run(context.Background(), client, proxyTestInput(command, `{}`, t))
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsAny(res.Text, "\r\x1b‮ ") || !strings.Contains(res.Text, "127.0.0.1:45678") {
				t.Fatalf("list: %q", res.Text)
			}
		})
	}
}
func TestDeviceTargetParsing(t *testing.T) {
	command, ok := byTool("device_port_open")
	if !ok {
		t.Fatal("missing command")
	}
	for _, target := range []string{"", "0", "65536", "-1", "http://host:80", "host", "host:abc", "::1:80", "host:80/path", "80 81"} {
		raw, _ := json.Marshal(map[string]string{"target": target})
		_, err := command.Run(context.Background(), nil, proxyTestInput(command, string(raw), t))
		if err == nil {
			t.Errorf("accepted %q", target)
		}
	}
}
