package api

import "time"

// Values of MemorySettings.Mode: how agents keep memories.
const (
	// MemoryModeProvider leaves memories to the features of the agent's own
	// program, as before: omo does nothing special and its memory routes
	// and commands refuse every call.
	MemoryModeProvider = "provider"
	// MemoryModeOmo keeps memories in omo's own memory store.
	MemoryModeOmo = "omo"
	// MemoryModeOff keeps no memories; omo's memory routes and commands
	// refuse every call as well.
	MemoryModeOff = "off"
)

// MemoryGlobalFilter is the project filter of a memory list that selects the
// global memories.
const MemoryGlobalFilter = "global"

// MemorySettings is the general settings group memory.
type MemorySettings struct {
	// Mode is provider (the default), omo or off.
	Mode string `yaml:"mode" json:"mode"`
	// MaxGlobal is how many global memories omo keeps; saving another one
	// is refused until one was removed. Lowering it deletes nothing.
	MaxGlobal int `yaml:"max_global" json:"max_global"`
	// MaxPerProject is how many memories one project may have; a memory of
	// several projects counts for each of them.
	MaxPerProject int `yaml:"max_per_project" json:"max_per_project"`
}

// MemoryAuthor says who saved a memory: the role, the agent's name and the
// ticket it worked on. The name is empty for the user and the ticket 0 for
// an agent without one (the CEO) and for the user. Sessions are never shown.
type MemoryAuthor struct {
	Role   Role   `json:"role"`
	Name   string `json:"name"`
	Ticket int    `json:"ticket"`
}

// Memory is a note an agent saved in omo's memory store. A global memory has
// no projects; any other one names the projects it belongs to.
type Memory struct {
	ID        string       `json:"id"`
	Title     string       `json:"title"`
	Body      string       `json:"body"`
	Global    bool         `json:"global"`
	Projects  []string     `json:"projects"`
	SavedBy   MemoryAuthor `json:"saved_by"`
	CreatedAt time.Time    `json:"created_at"`
}

// CreateMemory is the body of POST /api/memories: a title of one line, the
// text, and either Global or at least one project id, never both.
type CreateMemory struct {
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Global   bool     `json:"global,omitempty"`
	Projects []string `json:"projects,omitempty"`
}

// MemoryList is the answer of GET /api/memories, newest first.
type MemoryList struct {
	Memories []Memory `json:"memories"`
}

// MemoryEventData is the data of memory.added and memory.removed: the
// memory without its text.
type MemoryEventData struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Global   bool     `json:"global"`
	Projects []string `json:"projects"`
}
