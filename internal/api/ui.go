package api

// UI protocol features are additive; clients ignore flags they do not know.
const (
	FeatureUIBrowserTunnel       = "ui.browser.tunnel.v1"
	FeatureUIForwardTunnel       = "ui.forwards.tunnel.v1"
	FeatureUICapabilities        = "ui.capabilities.v1"
	FeatureUINotificationPolling = "ui.notifications.poll.v1"
)

// UICapabilities is the request and response of POST /api/ui/capabilities.
// Each side lists its own features, without requiring exact version parity.
type UICapabilities struct {
	Features []string `json:"features"`
}

// UINotification is a system notification derived from a committed event.
// Destination is a board-relative path, never an external address.
type UINotification struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // mention, question, attention or review
	Title       string `json:"title"`
	Body        string `json:"body"`
	Destination string `json:"destination"`
}

// UINotificationFeed is the answer of GET /api/ui/notifications.
// Cursors are decimal strings to preserve 64-bit event IDs in every client.
type UINotificationFeed struct {
	Notifications []UINotification `json:"notifications"`
	NextCursor    string           `json:"next_cursor"`
	// HasMore refers to unscanned events; a page may contain no notifications.
	HasMore bool `json:"has_more"`
}

// UINotificationCursorReset accompanies a conflict for unavailable history.
// ResetCursor replays retained events; LatestCursor starts after all history.
type UINotificationCursorReset struct {
	ResetCursor  string `json:"reset_cursor"`
	LatestCursor string `json:"latest_cursor"`
}

// FeatureUIDevice enables desktop UI reverse TCP forwarding. Stream sockets use
// their own subprotocol, but are discovered through this feature flag.
const (
	FeatureUIDevice        = "ui.device.v1"
	UIDeviceStreamProtocol = "ui.device.stream.v1"
)

// UIDeviceTarget is resolved and connected only by the UI computer.
type UIDeviceTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// UIDeviceForward is a listener on the core host, not on the UI computer.
type UIDeviceForward struct {
	Target  UIDeviceTarget `json:"target"`
	Address string         `json:"address"`
	// Owner is empty for user-named targets; otherwise user or agent display name.
	Owner string `json:"owner,omitempty"`
}

// UIDevice is ephemeral: its channel closing revokes all its listeners/streams.
type UIDevice struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	PortMode string            `json:"port_mode"`
	Targets  []UIDeviceTarget  `json:"targets"`
	Terminal bool              `json:"terminal"`
	Forwards []UIDeviceForward `json:"forwards"`
}

type UIDeviceList struct {
	Devices []UIDevice `json:"devices"`
}

// UIDeviceMessage carries control JSON only. See wiki/ui-api.md for the
// direction, required fields and lifecycle of each Type. Terminal is reserved
// state for the terminal protocol; this feature does not execute commands.
type UIDeviceMessage struct {
	Type     string           `json:"type"`
	ID       string           `json:"id,omitempty"`
	Name     string           `json:"name,omitempty"`
	PortMode string           `json:"port_mode,omitempty"`
	Targets  []UIDeviceTarget `json:"targets,omitempty"`
	Terminal bool             `json:"terminal,omitempty"`
	Target   *UIDeviceTarget  `json:"target,omitempty"`
	// Owner names who asks, in an approve request: the agent's display name or "user".
	Owner    string    `json:"owner,omitempty"`
	Approved bool      `json:"approved,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Code     string    `json:"code,omitempty"`
	Device   *UIDevice `json:"device,omitempty"`
}

// UIDevicePortRequest selects a target and optionally a connected device name.
type UIDevicePortRequest struct {
	Device string `json:"device,omitempty"`
	Host   string `json:"host,omitempty"`
	Port   int    `json:"port"`
}
