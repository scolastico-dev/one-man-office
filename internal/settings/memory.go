package settings

import "github.com/scolastico-dev/one-man-office/internal/api"

// Defaults of the memory group: how many global memories and how many
// memories per project omo keeps.
const (
	DefaultMemoryMaxGlobal     = 20
	DefaultMemoryMaxPerProject = 20
)

// maxMemoryLimit bounds memory.max_global and memory.max_per_project.
const maxMemoryLimit = 1000

// validateMemory checks the memory group.
func validateMemory(m api.MemorySettings) error {
	switch m.Mode {
	case api.MemoryModeProvider, api.MemoryModeOmo, api.MemoryModeOff:
	default:
		return fieldErr("memory.mode", "memory.mode must be %s, %s or %s", api.MemoryModeProvider, api.MemoryModeOmo, api.MemoryModeOff)
	}
	if m.MaxGlobal < 1 || m.MaxGlobal > maxMemoryLimit {
		return fieldErr("memory.max_global", "memory.max_global must be between 1 and %d", maxMemoryLimit)
	}
	if m.MaxPerProject < 1 || m.MaxPerProject > maxMemoryLimit {
		return fieldErr("memory.max_per_project", "memory.max_per_project must be between 1 and %d", maxMemoryLimit)
	}
	return nil
}
