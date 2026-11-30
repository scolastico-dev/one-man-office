package apiclient

import (
	"context"
	"net/http"
	"net/url"

	"github.com/scolastico-dev/one-man-office/internal/api"
)

// SaveMemory stores a memory in omo's memory store.
func (c *Client) SaveMemory(ctx context.Context, req api.CreateMemory) (api.Memory, error) {
	var out api.Memory
	err := c.Do(ctx, http.MethodPost, "/api/memories", req, &out)
	return out, err
}

// Memory returns the memory id.
func (c *Client) Memory(ctx context.Context, id string) (api.Memory, error) {
	var out api.Memory
	err := c.Do(ctx, http.MethodGet, "/api/memories/"+url.PathEscape(id), nil, &out)
	return out, err
}

// Memories lists memories, newest first: all of them, or those of a project
// id or api.MemoryGlobalFilter, optionally only those whose title or body
// contain search.
func (c *Client) Memories(ctx context.Context, project, search string) (api.MemoryList, error) {
	q := url.Values{}
	if project != "" {
		q.Set("project", project)
	}
	if search != "" {
		q.Set("q", search)
	}
	path := "/api/memories"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out api.MemoryList
	err := c.Do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// RemoveMemory deletes the memory id.
func (c *Client) RemoveMemory(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, "/api/memories/"+url.PathEscape(id), nil, nil)
}
