package apiclient

import (
	"context"
	"net/http"

	"github.com/scolastico-dev/one-man-office/internal/api"
)

// Devices lists the UI computers currently connected to the core.
func (c *Client) Devices(ctx context.Context) (api.UIDeviceList, error) {
	var out api.UIDeviceList
	err := c.Do(ctx, http.MethodGet, "/api/devices", nil, &out)
	return out, err
}

// OpenDevicePort asks the selected UI to authorize and probe a target before
// publishing a loopback listener on the core host.
func (c *Client) OpenDevicePort(ctx context.Context, in api.UIDevicePortRequest) (api.UIDeviceForward, error) {
	var out api.UIDeviceForward
	err := c.Do(ctx, http.MethodPost, "/api/devices/ports/open", in, &out)
	return out, err
}

// CloseDevicePort removes an agent-created forward owned by this caller.
func (c *Client) CloseDevicePort(ctx context.Context, in api.UIDevicePortRequest) error {
	return c.Do(ctx, http.MethodPost, "/api/devices/ports/close", in, nil)
}
