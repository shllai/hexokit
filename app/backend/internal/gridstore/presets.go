package gridstore

import (
	"errors"
	"fmt"
	"log/slog"

	"hexokit/internal/validate"
)

// PresetBinding represents one workspace-level or tab-level agent_preset setting in Grid.
type PresetBinding struct {
	WorkspaceID string `json:"workspace_id"`
	TabID       string `json:"tab_id,omitempty"` // "" for workspace-level binding
	Preset      string `json:"preset"`
}

// ResolveGridPreset applies Grid's 2-tier agent preset precedence:
// Tab.agent_preset > Workspace.agent_preset. Invalid stored names are skipped
// with a debug log so a malformed hand-edit never blocks gig.
func ResolveGridPreset(tabPreset, wsPreset, tabTitle, wsSlug string) (preset, source string) {
	candidates := []struct {
		value  string
		source string
	}{
		{tabPreset, "tab " + tabTitle},
		{wsPreset, "workspace " + wsSlug},
	}
	for _, c := range candidates {
		if c.value == "" {
			continue
		}
		if msg := validate.ValidateAgentPresetName(c.value); msg != "" {
			slog.Debug("gridstore: ignoring invalid agent_preset", "source", c.source, "reason", msg)
			continue
		}
		return c.value, c.source
	}
	return "", ""
}

// ListPresetBindings scans all Grid workspaces and returns every non-empty
// workspace and tab agent_preset binding.
func (s *Store) ListPresetBindings() ([]PresetBinding, error) {
	wsIDs, err := s.ListWorkspaceIDs()
	if err != nil {
		return nil, err
	}
	var out []PresetBinding
	for _, wsID := range wsIDs {
		doc, rerr := s.ReadWorkspace(wsID)
		if rerr != nil {
			continue
		}
		if doc.AgentPreset != "" {
			out = append(out, PresetBinding{
				WorkspaceID: doc.ID,
				Preset:      doc.AgentPreset,
			})
		}
		for _, tabID := range doc.TabOrder {
			tab, ok := doc.Tabs[tabID]
			if !ok || tab.AgentPreset == "" {
				continue
			}
			out = append(out, PresetBinding{
				WorkspaceID: doc.ID,
				TabID:       tab.ID,
				Preset:      tab.AgentPreset,
			})
		}
	}
	return out, nil
}

// UpdatePresetBinding atomically sets or clears (newPreset == "") a workspace
// or tab agent_preset via MutateWorkspace, retrying once on concurrent RevConflictError.
func (s *Store) UpdatePresetBinding(wsID, tabID, newPreset string) error {
	if newPreset != "" {
		if msg := validate.ValidateAgentPresetName(newPreset); msg != "" {
			return fmt.Errorf("%w: %s", ErrValidation, msg)
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		doc, err := s.ReadWorkspace(wsID)
		if err != nil {
			return err
		}
		_, _, _, merr := s.MutateWorkspace(wsID, doc.Rev, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
			if tabID == "" {
				d.AgentPreset = newPreset
				return nil, nil
			}
			tab, ok := d.Tabs[tabID]
			if !ok {
				return nil, ErrNotFound
			}
			tab.AgentPreset = newPreset
			d.Tabs[tabID] = tab
			return nil, nil
		})
		if merr == nil {
			return nil
		}
		var rc *RevConflictError
		if !errors.As(merr, &rc) {
			return merr
		}
	}
	return fmt.Errorf("gridstore: preset update conflict on %s", wsID)
}

// SweepPresetRename renames every workspace/tab agent_preset matching from -> to.
func (s *Store) SweepPresetRename(from, to string) (int, error) {
	bindings, err := s.ListPresetBindings()
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, b := range bindings {
		if b.Preset != from {
			continue
		}
		if err := s.UpdatePresetBinding(b.WorkspaceID, b.TabID, to); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

// SweepPresetDelete clears every workspace/tab agent_preset matching name.
func (s *Store) SweepPresetDelete(name string) (int, error) {
	return s.SweepPresetRename(name, "")
}
