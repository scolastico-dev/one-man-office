package aicmd

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
)

type devicePortIn struct {
	Target string `json:"target" arg:"0" jsonschema:"target [HOST:]PORT on the UI computer; omit host for 127.0.0.1; bracket IPv6"`
	Device string `json:"device,omitempty" flag:"device" help:"connected UI device name (default: the only device with ports enabled)" jsonschema:"connected device name; omit only when exactly one device has ports enabled"`
}

func (in devicePortIn) request() (api.UIDevicePortRequest, error) {
	host, port := "127.0.0.1", in.Target
	if strings.Contains(in.Target, ":") {
		var err error
		host, port, err = net.SplitHostPort(in.Target)
		if err != nil || host == "" {
			return api.UIDevicePortRequest{}, fmt.Errorf("target must be [HOST:]PORT; bracket IPv6 hosts")
		}
	}
	if port == "" || strings.ContainsFunc(port, func(c rune) bool { return c < '0' || c > '9' }) {
		return api.UIDevicePortRequest{}, fmt.Errorf("target port must be 1 to 65535")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return api.UIDevicePortRequest{}, fmt.Errorf("target port must be 1 to 65535")
	}
	if strings.ContainsAny(host, " /\\@?#\r\n\t%") {
		return api.UIDevicePortRequest{}, fmt.Errorf("invalid target host")
	}
	return api.UIDevicePortRequest{Device: in.Device, Host: host, Port: n}, nil
}
func (in devicePortIn) check() error { _, err := in.request(); return err }
func deviceCommands() []Command {
	return []Command{
		Def("device list", "List connected UI computers, port modes and core loopback addresses", everyone, deviceList).help("list",
			"List connected UI devices and their available TCP forwards. Addresses belong to the omo host.", "  omo ai device list"),
		Def("device port open", "Open a UI-computer target through a core loopback listener", everyone, devicePortOpen).help("open [HOST:]PORT [--device NAME]",
			`Requires agents mode. Omit HOST for the UI computer's loopback. Other hosts
need approval on that UI unless already named or reachable through an existing
forward. The UI may refuse any stream. Manual mode permits only the listed
addresses and does not let agents add targets. A successful open probes the
UI target and prints an address on the omo host. The forward ends on device
disconnect or revocation. Use --device when several enabled devices exist.`, "  omo ai device port open 3000 --device laptop"),
		Def("device port close", "Close a UI-computer forward you created", everyone, devicePortClose).help("close [HOST:]PORT [--device NAME]",
			"Close your own agent-created forward and its connections. User-named targets are controlled by the UI.", "  omo ai device port close 3000 --device laptop"),
	}
}
func deviceList(ctx context.Context, c *apiclient.Client, _ noInput) (Result, error) {
	list, err := c.Devices(ctx)
	if err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		if len(list.Devices) == 0 {
			fmt.Fprintln(w, "no devices")
		}
		for _, d := range list.Devices {
			fmt.Fprintf(w, "%s: ports %s\n", OneLine(d.Name), OneLine(d.PortMode))
			for _, f := range d.Forwards {
				fmt.Fprintf(w, "  %s: %s\n", OneLine(net.JoinHostPort(f.Target.Host, strconv.Itoa(f.Target.Port))), OneLine(f.Address))
			}
		}
	})), nil
}
func devicePortOpen(ctx context.Context, c *apiclient.Client, in devicePortIn) (Result, error) {
	req, err := in.request()
	if err != nil {
		return Result{}, err
	}
	f, err := c.OpenDevicePort(ctx, req)
	if err != nil {
		return Result{}, err
	}
	return last(c, "address on omo host: "+OneLine(f.Address)+"\n"), nil
}
func devicePortClose(ctx context.Context, c *apiclient.Client, in devicePortIn) (Result, error) {
	req, err := in.request()
	if err != nil {
		return Result{}, err
	}
	if err = c.CloseDevicePort(ctx, req); err != nil {
		return Result{}, err
	}
	return last(c, "device forward closed\n"), nil
}
