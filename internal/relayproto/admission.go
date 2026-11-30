package relayproto

import "time"

// Provider is the public presentation of a relay-configured OIDC provider.
type Provider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Discovery struct {
	Mode      string     `json:"mode"`
	Providers []Provider `json:"providers"`
}

// Principal contains only the verified account tuple and presentation alias.
// Admission does not confer endpoint trust or authorize a device.
type Principal struct {
	Provider string `json:"provider"`
	Issuer   string `json:"issuer"`
	Subject  string `json:"subject"`
}

type Admission struct {
	Principal Principal `json:"principal"`
	HostID    string    `json:"host_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type SignIn struct {
	SignInURL     string    `json:"sign_in_url"`
	HandoffID     string    `json:"handoff_id"`
	HandoffSecret string    `json:"handoff_secret"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type Credential struct {
	Credential string `json:"credential"`
	Admission
}
