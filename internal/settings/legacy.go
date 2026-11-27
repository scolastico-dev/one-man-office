package settings

import (
	"slices"

	"github.com/scolastico-dev/one-man-office/internal/api"
)

// migrateLegacyLocked finishes the move of lsp.force_chat to the profiles: a
// settings.yaml that still held the key (every save of earlier versions wrote
// it) is loaded without it, each listed agent program forces chat on its
// profiles that have no lsp_delivery yet, and settings.yaml is written again
// without the key. A write that fails keeps the marker, so the next scan
// tries again. It runs with the state lock held and returns the changes it
// made.
func (s *Store) migrateLegacyLocked() []Change {
	if !s.hasLegacyForceChat {
		return nil
	}
	var changes []Change
	for name, p := range s.profiles {
		if p.LSPDelivery != api.LSPDeliveryAuto || !slices.Contains(s.legacyForceChat, p.CLI) {
			continue
		}
		p.LSPDelivery = api.LSPDeliveryChat
		data, err := encodeYAML(p)
		if err != nil || s.writeFile(s.profilePath(name), data) != nil {
			return changes
		}
		s.profiles[name] = p
		changes = append(changes, Change{Section: SectionProfiles, Name: name})
	}
	data, err := encodeYAML(api.General(s.general))
	if err != nil || s.writeFile(s.generalPath(), data) != nil {
		return changes
	}
	s.hasLegacyForceChat, s.legacyForceChat = false, nil
	return append(changes, Change{Section: SectionGeneral})
}
