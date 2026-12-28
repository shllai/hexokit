package gridstore

import (
	"fmt"
	"strconv"
	"strings"

	"hexokit/internal/hexomux"
)

// ResolvedTarget is the result of resolving a canonical or legacy Grid tab/surface reference.
type ResolvedTarget struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceSlug string `json:"workspace_slug"`
	MuxID         string `json:"mux_id"`
	TabID         string `json:"tab_id"`
	SurfaceID     string `json:"surface_id,omitempty"`
	ResourceID    string `json:"resource_id,omitempty"`
	CanonicalPath string `json:"canonical_path"`
	CanonicalURL  string `json:"canonical_url,omitempty"`
}

// ResolveTarget bridges canonical Grid targets (tab_<ulid>#sfc_<ulid>) and legacy
// numeric tmux targets (@N / N, #%P, #web/<n>, #<kind>) to exact Grid IDs.
func (s *Store) ResolveTarget(wsSlugOrID, tabOrLegacyWindow, fragment string) (ResolvedTarget, error) {
	return s.ResolveTargetWithOrigin("", wsSlugOrID, tabOrLegacyWindow, fragment)
}

// ResolveTargetWithOrigin resolves the target and formats CanonicalURL when origin is non-empty.
func (s *Store) ResolveTargetWithOrigin(origin, wsSlugOrID, tabOrLegacyWindow, fragment string) (ResolvedTarget, error) {
	wsID, err := s.ResolveWorkspaceID(wsSlugOrID)
	if err != nil {
		return ResolvedTarget{}, err
	}
	doc, err := s.ReadWorkspace(wsID)
	if err != nil {
		return ResolvedTarget{}, err
	}

	tab, err := resolveTabInWorkspace(doc, tabOrLegacyWindow)
	if err != nil {
		return ResolvedTarget{}, err
	}

	out := ResolvedTarget{
		WorkspaceID:   doc.ID,
		WorkspaceSlug: doc.Slug,
		MuxID:         doc.MuxID,
		TabID:         tab.ID,
		CanonicalPath: "/workspace/" + doc.Slug + "/" + tab.ID,
	}

	frag := strings.TrimPrefix(strings.TrimSpace(fragment), "#")
	if frag != "" {
		sfc, err := resolveFragmentInTab(doc, tab, frag)
		if err != nil {
			return ResolvedTarget{}, err
		}
		out.SurfaceID = sfc.ID
		out.ResourceID = sfc.ResourceID
		out.CanonicalPath += "#" + sfc.ID
	}

	if origin != "" {
		out.CanonicalURL = strings.TrimRight(origin, "/") + out.CanonicalPath
	}
	return out, nil
}

func resolveTabInWorkspace(doc WorkspaceDoc, tabOrLegacy string) (Tab, error) {
	if tabOrLegacy == "" {
		return Tab{}, fmt.Errorf("%w: tab target is required", ErrValidation)
	}
	if strings.HasPrefix(tabOrLegacy, PrefixTab) {
		if err := ValidateTabID(tabOrLegacy); err != nil {
			return Tab{}, err
		}
		tab, ok := doc.Tabs[tabOrLegacy]
		if !ok {
			return Tab{}, ErrNotFound
		}
		return tab, nil
	}

	// Legacy numeric {N} or @{N} -> match tab.legacy_window_id == "@N"
	winID := tabOrLegacy
	if !strings.HasPrefix(winID, "@") {
		winID = "@" + winID
	}
	if !isDigits(strings.TrimPrefix(winID, "@")) {
		return Tab{}, fmt.Errorf("%w: invalid tab target %q", ErrValidation, tabOrLegacy)
	}
	for _, id := range doc.TabOrder {
		if t, ok := doc.Tabs[id]; ok && t.LegacyWindowID == winID {
			return t, nil
		}
	}
	return Tab{}, ErrNotFound
}

func resolveFragmentInTab(doc WorkspaceDoc, tab Tab, frag string) (Surface, error) {
	dfs := DFSSurfaces(tab.Layout)
	inTab := make(map[string]struct{}, len(dfs))
	for _, id := range dfs {
		inTab[id] = struct{}{}
	}

	if strings.HasPrefix(frag, PrefixSurface) {
		if err := ValidateSurfaceID(frag); err != nil {
			return Surface{}, err
		}
		if _, ok := inTab[frag]; !ok {
			return Surface{}, ErrNotFound
		}
		sfc, ok := doc.Surfaces[frag]
		if !ok {
			return Surface{}, ErrNotFound
		}
		return sfc, nil
	}

	if strings.HasPrefix(frag, "%") {
		paneDigits := strings.TrimPrefix(frag, "%")
		if !isDigits(paneDigits) {
			return Surface{}, fmt.Errorf("%w: invalid pane fragment %q", ErrValidation, frag)
		}
		for _, sfcID := range dfs {
			sfc, ok := doc.Surfaces[sfcID]
			if !ok || sfc.Kind != SurfaceTerminal {
				continue
			}
			if res, rok := doc.Resources[sfc.ResourceID]; rok && res.Terminal != nil && res.Terminal.LegacyPaneID == frag {
				return sfc, nil
			}
		}
		return Surface{}, ErrNotFound
	}

	if strings.HasPrefix(frag, "web/") {
		idxStr := strings.TrimPrefix(frag, "web/")
		if !isDigits(idxStr) {
			return Surface{}, fmt.Errorf("%w: invalid web fragment %q", ErrValidation, frag)
		}
		n, err := strconv.Atoi(idxStr)
		if err != nil || n < 1 {
			return Surface{}, fmt.Errorf("%w: invalid web fragment index %q", ErrValidation, frag)
		}
		seen := 0
		for _, sfcID := range dfs {
			sfc, ok := doc.Surfaces[sfcID]
			if ok && sfc.Kind == SurfaceWebview {
				seen++
				if seen == n {
					return sfc, nil
				}
			}
		}
		return Surface{}, ErrNotFound
	}

	var wantKind SurfaceKind
	switch strings.ToLower(frag) {
	case "tty", "terminal":
		wantKind = SurfaceTerminal
	case "web", "webview":
		wantKind = SurfaceWebview
	case "code", "vscode":
		wantKind = SurfaceVSCode
	case "gui":
		wantKind = SurfaceGUI
	default:
		return Surface{}, fmt.Errorf("%w: unknown surface fragment %q", ErrValidation, frag)
	}

	for _, sfcID := range dfs {
		sfc, ok := doc.Surfaces[sfcID]
		if ok && sfc.Kind == wantKind {
			return sfc, nil
		}
	}
	return Surface{}, ErrNotFound
}

// ResolveTerminalOwner locates the WorkspaceDoc, Tab (if currently placed), and
// Surface owning (muxID, terminalID) by scanning grid/workspaces/*.json.
func (s *Store) ResolveTerminalOwner(muxID string, terminalID uint64) (WorkspaceDoc, *Tab, *Surface, bool, error) {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return WorkspaceDoc{}, nil, nil, false, err
	}
	if terminalID == 0 {
		return WorkspaceDoc{}, nil, nil, false, fmt.Errorf("%w: terminal_id must be non-zero", ErrValidation)
	}
	wsIDs, err := s.ListWorkspaceIDs()
	if err != nil {
		return WorkspaceDoc{}, nil, nil, false, err
	}
	for _, wsID := range wsIDs {
		doc, rerr := s.ReadWorkspace(wsID)
		if rerr != nil {
			continue
		}
		var matchedResID string
		for resID, res := range doc.Resources {
			if res.Kind == SurfaceTerminal && res.Terminal != nil &&
				res.Terminal.MuxID == muxID && res.Terminal.TerminalID == terminalID {
				matchedResID = resID
				break
			}
		}
		if matchedResID == "" {
			continue
		}
		for sfcID, sfc := range doc.Surfaces {
			if sfc.ResourceID != matchedResID {
				continue
			}
			sfcCopy := sfc
			for _, tabID := range doc.TabOrder {
				tab := doc.Tabs[tabID]
				if FindSurfaceStack(tab.Layout, sfcID) != nil {
					tabCopy := tab
					return doc, &tabCopy, &sfcCopy, true, nil
				}
			}
			return doc, nil, &sfcCopy, true, nil
		}
		return doc, nil, nil, true, nil
	}
	return WorkspaceDoc{}, nil, nil, false, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
