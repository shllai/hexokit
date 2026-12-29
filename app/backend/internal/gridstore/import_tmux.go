package gridstore

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/snapshot"
)

// ImportTmuxOptions customizes how a tmux Snapshot is imported into Grid.
type ImportTmuxOptions struct {
	Slug string
	Name string
}

// ImportTmuxSnapshot performs a read-only translation of a captured tmux
// snapshot into a new durable Grid WorkspaceDoc (never modifying tmux or
// snapshots/). Session names become tab tags, @rk_ses_color maps to tag_styles,
// legacy_window_id/legacy_pane_id are preserved for URL bridging, and non-empty
// @rk_ses_agent_preset is propagated once onto tabs lacking @rk_win_agent_preset.
func ImportTmuxSnapshot(store *Store, snap *snapshot.Snapshot, opts ImportTmuxOptions) (WorkspaceDoc, error) {
	if store == nil {
		return WorkspaceDoc{}, fmt.Errorf("%w: nil store", ErrValidation)
	}
	if snap == nil {
		return WorkspaceDoc{}, fmt.Errorf("%w: nil snapshot", ErrValidation)
	}

	explicitSlug := strings.TrimSpace(opts.Slug) != ""
	rawSlug := strings.TrimSpace(opts.Slug)
	if rawSlug == "" {
		rawSlug = normalizeImportedSlug(snap.Server)
	}
	if err := ValidateWorkspaceSlug(rawSlug); err != nil {
		return WorkspaceDoc{}, err
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = snap.Server
	}
	if strings.TrimSpace(name) == "" {
		name = rawSlug
	}

	wsID := NewWorkspaceID()
	doc := WorkspaceDoc{
		SchemaVersion: SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsID,
		Slug:          rawSlug,
		Name:          name,
		MuxID:         wsID,
		AgentPreset:   snap.ServerAgentPreset,
		TagStyles:     map[string]TagStyle{},
		TabOrder:      []string{},
		Tabs:          map[string]Tab{},
		Surfaces:      map[string]Surface{},
		Resources:     map[string]Resource{},
	}

	// Order sessions by snap.SessionOrder then remaining sessions.
	byName := make(map[string]snapshot.Session, len(snap.Sessions))
	for _, sess := range snap.Sessions {
		byName[sess.Name] = sess
	}
	var orderedSessions []snapshot.Session
	seenSess := make(map[string]bool, len(snap.Sessions))
	for _, sname := range snap.SessionOrder {
		if sess, ok := byName[sname]; ok && !seenSess[sname] {
			seenSess[sname] = true
			orderedSessions = append(orderedSessions, sess)
		}
	}
	for _, sess := range snap.Sessions {
		if !seenSess[sess.Name] {
			seenSess[sess.Name] = true
			orderedSessions = append(orderedSessions, sess)
		}
	}

	windowToTab := make(map[string]string) // legacy @N -> tab_id
	var nextPlaceholderTermID uint64 = 1001

	for _, sess := range orderedSessions {
		tagName := sanitizeImportedTag(sess.Name)
		if tagName != "" && sess.Color != "" {
			doc.TagStyles[tagName] = TagStyle{Color: sess.Color}
		}

		for _, win := range sess.Windows {
			if existingTabID, dup := windowToTab[win.ID]; dup && win.ID != "" {
				if tagName != "" {
					existing := doc.Tabs[existingTabID]
					if !slices.Contains(existing.Tags, tagName) {
						existing.Tags = append(existing.Tags, tagName)
						doc.Tabs[existingTabID] = existing
					}
				}
				continue
			}

			tabID := NewTabID()
			if win.ID != "" {
				windowToTab[win.ID] = tabID
			}

			title := strings.TrimSpace(win.Name)
			if title == "" {
				title = win.ID
			}
			if title == "" {
				title = "Tab"
			}

			preset := win.AgentPreset
			if preset == "" && sess.AgentPreset != "" {
				preset = sess.AgentPreset
			}

			var tags []string
			if tagName != "" {
				tags = []string{tagName}
			}

			tab := Tab{
				ID:             tabID,
				Title:          title,
				Tags:           tags,
				Color:          win.Color,
				Marker:         string(win.Marker),
				Flair:          string(win.Flair),
				Note:           parseLegacyNote(win.Note),
				Role:           string(win.Role),
				Owner:          string(win.Owner),
				OriginGroup:    sess.Name,
				AgentPreset:    preset,
				LegacyWindowID: win.ID,
			}

			var stackNodes []*LayoutNode

			// Import panes as terminal surfaces (recreatable via Spawn spec).
			for _, pane := range win.Panes {
				sfcID := NewSurfaceID()
				resID := NewResourceID()
				tid := nextPlaceholderTermID
				nextPlaceholderTermID++

				doc.Resources[resID] = Resource{
					ID:   resID,
					Kind: SurfaceTerminal,
					Terminal: &TerminalResource{
						MuxID:           wsID,
						TerminalID:      tid,
						LastIncarnation: 0,
						LegacyPaneID:    pane.ID,
						Spawn: &TerminalSpawnSpec{
							Cwd:  pane.Cwd,
							Cols: defaultTermCols,
							Rows: defaultTermRows,
						},
					},
				}
				doc.Surfaces[sfcID] = Surface{
					ID:         sfcID,
					Kind:       SurfaceTerminal,
					ResourceID: resID,
				}
				stkID := NewStackID()
				stackNodes = append(stackNodes, &LayoutNode{
					Type:            LayoutStack,
					ID:              stkID,
					ActiveSurfaceID: sfcID,
					SurfaceIDs:      []string{sfcID},
				})
			}

			// Import web tabs into a stacked webview group.
			if len(win.WebTabs) > 0 {
				var webSurfaceIDs []string
				for i, rawURL := range win.WebTabs {
					if strings.TrimSpace(rawURL) == "" {
						continue
					}
					var root string
					if i < len(win.WebRoots) {
						root = win.WebRoots[i]
					}
					sfcID := NewSurfaceID()
					resID := NewResourceID()
					doc.Resources[resID] = Resource{
						ID:   resID,
						Kind: SurfaceWebview,
						Webview: &WebviewResource{
							URL:         rawURL,
							PresentRoot: root,
						},
					}
					doc.Surfaces[sfcID] = Surface{
						ID:         sfcID,
						Kind:       SurfaceWebview,
						ResourceID: resID,
					}
					webSurfaceIDs = append(webSurfaceIDs, sfcID)
				}
				if len(webSurfaceIDs) > 0 {
					activeID := webSurfaceIDs[0]
					if win.WebActive >= 1 && win.WebActive <= len(webSurfaceIDs) {
						activeID = webSurfaceIDs[win.WebActive-1]
					}
					stackNodes = append(stackNodes, &LayoutNode{
						Type:            LayoutStack,
						ID:              NewStackID(),
						ActiveSurfaceID: activeID,
						SurfaceIDs:      webSurfaceIDs,
					})
				}
			}

			// Import code-server surface if CodeRoot set or "code" in RkLayout.
			if win.CodeRoot != "" || strings.Contains(win.RkLayout, "code") {
				sfcID := NewSurfaceID()
				resID := NewResourceID()
				doc.Resources[resID] = Resource{
					ID:     resID,
					Kind:   SurfaceVSCode,
					VSCode: &VSCodeResource{Folder: win.CodeRoot},
				}
				doc.Surfaces[sfcID] = Surface{
					ID:         sfcID,
					Kind:       SurfaceVSCode,
					ResourceID: resID,
				}
				stackNodes = append(stackNodes, &LayoutNode{
					Type:            LayoutStack,
					ID:              NewStackID(),
					ActiveSurfaceID: sfcID,
					SurfaceIDs:      []string{sfcID},
				})
			}

			if len(stackNodes) == 1 {
				tab.Layout = stackNodes[0]
				tab.FocusedStackID = stackNodes[0].ID
			} else if len(stackNodes) > 1 {
				weights := make([]float64, len(stackNodes))
				for i := range weights {
					weights[i] = 1.0
				}
				norm, _ := NormalizeWeights(weights)
				tab.Layout = &LayoutNode{
					Type:     LayoutSplit,
					Dir:      SplitHorizontal,
					Weights:  norm,
					Children: stackNodes,
				}
				tab.FocusedStackID = stackNodes[0].ID
			}

			doc.TabOrder = append(doc.TabOrder, tabID)
			doc.Tabs[tabID] = tab
		}
	}

	if len(doc.TagStyles) == 0 {
		doc.TagStyles = nil
	}

	host, err := store.ReadHost()
	if err != nil {
		return WorkspaceDoc{}, err
	}
	// Ensure unique slug on host when slug was omitted and imported multiple times;
	// explicit slug collisions are rejected by CreateWorkspace with ErrDuplicateSlug.
	if !explicitSlug {
		baseSlug := doc.Slug
		for idx := 2; ; idx++ {
			dup := false
			for _, ws := range host.Workspaces {
				if ws.Slug == doc.Slug {
					dup = true
					break
				}
			}
			if !dup {
				break
			}
			doc.Slug = fmt.Sprintf("%s-%d", baseSlug, idx)
		}
	}

	_, created, _, err := store.CreateWorkspace(doc, host.Rev, OpSpec{})
	if err != nil {
		return WorkspaceDoc{}, err
	}
	return created, nil
}

func normalizeImportedSlug(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for i := 0; i < len(lower) && b.Len() < 64; i++ {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.TrimLeft(b.String(), "._-")
	if out == "" {
		return "imported"
	}
	return strings.ReplaceAll(out, "..", "-")
}

func sanitizeImportedTag(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(trimmed) && b.Len() < 64; i++ {
		c := trimmed[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.TrimLeft(b.String(), "._:-")
	out = strings.ReplaceAll(out, "..", "-")
	if ValidateTag(out) != nil {
		return ""
	}
	return out
}

func parseLegacyNote(raw string) *TabNote {
	if raw == "" {
		return nil
	}
	epochStr, text, ok := strings.Cut(raw, ":")
	if !ok {
		return &TabNote{Text: raw, At: time.Now().Unix()}
	}
	at, err := strconv.ParseInt(epochStr, 10, 64)
	if err != nil {
		return &TabNote{Text: raw, At: time.Now().Unix()}
	}
	return &TabNote{Text: text, At: at}
}
