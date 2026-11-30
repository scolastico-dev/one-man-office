package apiclient

import (
	"context"

	"github.com/scolastico-dev/one-man-office/internal/api"
)

// CreateRepository initializes a new local repository and registers it.
func (c *Client) CreateRepository(ctx context.Context, req api.CreateProject) (api.Project, error) {
	var out api.Project
	err := c.Do(ctx, "POST", "/api/maintenance/repository", req, &out)
	return out, err
}

// AddProject registers an existing local repository.
func (c *Client) AddProject(ctx context.Context, req api.CreateProject) (api.Project, error) {
	var out api.Project
	err := c.Do(ctx, "POST", "/api/maintenance/project", req, &out)
	return out, err
}

// ReloadSettings reloads live settings; server start options need a restart.
func (c *Client) ReloadSettings(ctx context.Context) (api.SettingsReload, error) {
	var out api.SettingsReload
	err := c.Do(ctx, "POST", "/api/maintenance/reload", struct{}{}, &out)
	return out, err
}

// RescanProjects waits for the existing workspace scanner's report.
func (c *Client) RescanProjects(ctx context.Context) (api.ScanReport, error) {
	var out api.ScanReport
	err := c.Do(ctx, "POST", "/api/maintenance/rescan", struct{}{}, &out)
	return out, err
}
