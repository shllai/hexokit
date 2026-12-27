package gridstore

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"hexokit/internal/hexomux"
)

const weightSumTolerance = 1e-6

// ErrValidation indicates a Grid document failed structural or input invariants.
var ErrValidation = errors.New("gridstore: validation failed")

// ValidateHost enforces structural and allowlist invariants on HostDoc.
func ValidateHost(doc HostDoc) error {
	if doc.SchemaVersion != SchemaVersion1 {
		return fmt.Errorf("%w: unsupported host schema_version %d", ErrValidation, doc.SchemaVersion)
	}
	if doc.Rev < 0 {
		return fmt.Errorf("%w: negative host rev %d", ErrValidation, doc.Rev)
	}
	seenOrder := make(map[string]struct{}, len(doc.WorkspaceOrder))
	for _, id := range doc.WorkspaceOrder {
		if err := ValidateWorkspaceID(id); err != nil {
			return fmt.Errorf("%w: workspace_order %v", ErrValidation, err)
		}
		if _, dup := seenOrder[id]; dup {
			return fmt.Errorf("%w: duplicate workspace_order entry %q", ErrValidation, id)
		}
		seenOrder[id] = struct{}{}
		if _, ok := doc.Workspaces[id]; !ok {
			return fmt.Errorf("%w: workspace_order entry %q missing from workspaces map", ErrValidation, id)
		}
	}
	if len(seenOrder) != len(doc.Workspaces) {
		return fmt.Errorf("%w: workspaces map length %d != workspace_order length %d", ErrValidation, len(doc.Workspaces), len(seenOrder))
	}
	seenSlugs := make(map[string]string, len(doc.Workspaces))
	for key, summary := range doc.Workspaces {
		if key != summary.ID {
			return fmt.Errorf("%w: workspace summary key %q != id %q", ErrValidation, key, summary.ID)
		}
		if err := ValidateWorkspaceID(summary.ID); err != nil {
			return fmt.Errorf("%w: workspace summary id %v", ErrValidation, err)
		}
		if err := ValidateWorkspaceSlug(summary.Slug); err != nil {
			return fmt.Errorf("%w: workspace summary slug %v", ErrValidation, err)
		}
		if strings.TrimSpace(summary.Name) == "" || hasUnsafeControlOnly(summary.Name) {
			return fmt.Errorf("%w: invalid workspace summary name %q", ErrValidation, summary.Name)
		}
		if err := hexomux.ValidateMuxID(summary.MuxID); err != nil {
			return fmt.Errorf("%w: workspace summary mux_id %v", ErrValidation, err)
		}
		if prevID, dup := seenSlugs[summary.Slug]; dup {
			return fmt.Errorf("%w: duplicate workspace slug %q (%s and %s)", ErrValidation, summary.Slug, prevID, summary.ID)
		}
		seenSlugs[summary.Slug] = summary.ID
	}
	return nil
}

// ValidateWorkspace enforces Schema v1 structural invariants on WorkspaceDoc:
// strict ID/slug/tag allowlists, tab_order bijection, 1:1 surface->resource and
// stack->surface placement, valid split weights, and focused_stack_id integrity.
func ValidateWorkspace(doc WorkspaceDoc) error {
	if doc.SchemaVersion != SchemaVersion1 {
		return fmt.Errorf("%w: unsupported workspace schema_version %d", ErrValidation, doc.SchemaVersion)
	}
	if doc.Rev < 0 {
		return fmt.Errorf("%w: negative workspace rev %d", ErrValidation, doc.Rev)
	}
	if err := ValidateWorkspaceID(doc.ID); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := ValidateWorkspaceSlug(doc.Slug); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if strings.TrimSpace(doc.Name) == "" || hasUnsafeControlOnly(doc.Name) {
		return fmt.Errorf("%w: invalid workspace name %q", ErrValidation, doc.Name)
	}
	if err := hexomux.ValidateMuxID(doc.MuxID); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	for tag := range doc.TagStyles {
		if err := ValidateTag(tag); err != nil {
			return fmt.Errorf("%w: tag_styles %v", ErrValidation, err)
		}
	}

	// Validate Resources.
	for key, res := range doc.Resources {
		if key != res.ID {
			return fmt.Errorf("%w: resource key %q != id %q", ErrValidation, key, res.ID)
		}
		if err := validateResource(res); err != nil {
			return err
		}
	}

	// Validate Surfaces and 1:1 resource references (unattached resources are permitted).
	usedResources := make(map[string]string, len(doc.Surfaces))
	for key, sfc := range doc.Surfaces {
		if key != sfc.ID {
			return fmt.Errorf("%w: surface key %q != id %q", ErrValidation, key, sfc.ID)
		}
		if err := ValidateSurfaceID(sfc.ID); err != nil {
			return fmt.Errorf("%w: %v", ErrValidation, err)
		}
		kind, err := ParseSurfaceKind(string(sfc.Kind))
		if err != nil {
			return fmt.Errorf("%w: surface %s %v", ErrValidation, sfc.ID, err)
		}
		if err := ValidateResourceID(sfc.ResourceID); err != nil {
			return fmt.Errorf("%w: surface %s resource_id %v", ErrValidation, sfc.ID, err)
		}
		res, ok := doc.Resources[sfc.ResourceID]
		if !ok {
			return fmt.Errorf("%w: surface %s references missing resource %s", ErrValidation, sfc.ID, sfc.ResourceID)
		}
		if res.Kind != kind {
			return fmt.Errorf("%w: surface %s kind %q != resource %s kind %q", ErrValidation, sfc.ID, kind, res.ID, res.Kind)
		}
		if prevSfc, dup := usedResources[sfc.ResourceID]; dup {
			return fmt.Errorf("%w: resource %s bound to multiple surfaces (%s and %s)", ErrValidation, sfc.ResourceID, prevSfc, sfc.ID)
		}
		usedResources[sfc.ResourceID] = sfc.ID
	}

	// Validate tab_order <-> tabs bijection.
	seenTabs := make(map[string]struct{}, len(doc.TabOrder))
	for _, tabID := range doc.TabOrder {
		if err := ValidateTabID(tabID); err != nil {
			return fmt.Errorf("%w: tab_order %v", ErrValidation, err)
		}
		if _, dup := seenTabs[tabID]; dup {
			return fmt.Errorf("%w: duplicate tab_order entry %q", ErrValidation, tabID)
		}
		seenTabs[tabID] = struct{}{}
		if _, ok := doc.Tabs[tabID]; !ok {
			return fmt.Errorf("%w: tab_order entry %q missing from tabs map", ErrValidation, tabID)
		}
	}
	if len(seenTabs) != len(doc.Tabs) {
		return fmt.Errorf("%w: tabs map length %d != tab_order length %d", ErrValidation, len(doc.Tabs), len(seenTabs))
	}

	// Validate each tab and global 1:1 surface placement across all tabs.
	placedSurfaces := make(map[string]string, len(doc.Surfaces))
	seenStacks := make(map[string]string)
	for key, tab := range doc.Tabs {
		if key != tab.ID {
			return fmt.Errorf("%w: tab key %q != id %q", ErrValidation, key, tab.ID)
		}
		if err := ValidateTabID(tab.ID); err != nil {
			return fmt.Errorf("%w: %v", ErrValidation, err)
		}
		if strings.TrimSpace(tab.Title) == "" || hasUnsafeControlOnly(tab.Title) {
			return fmt.Errorf("%w: tab %s has invalid title %q", ErrValidation, tab.ID, tab.Title)
		}
		for _, tag := range tab.Tags {
			if err := ValidateTag(tag); err != nil {
				return fmt.Errorf("%w: tab %s tag %v", ErrValidation, tab.ID, err)
			}
		}
		if tab.Layout == nil {
			if tab.FocusedStackID != "" {
				return fmt.Errorf("%w: tab %s has focused_stack_id %q with nil layout", ErrValidation, tab.ID, tab.FocusedStackID)
			}
			continue
		}
		tabStacks := make(map[string]struct{})
		if err := validateLayoutNode(tab.Layout, tab.ID, doc.Surfaces, placedSurfaces, seenStacks, tabStacks); err != nil {
			return err
		}
		if tab.FocusedStackID == "" {
			return fmt.Errorf("%w: tab %s missing focused_stack_id for non-nil layout", ErrValidation, tab.ID)
		}
		if _, ok := tabStacks[tab.FocusedStackID]; !ok {
			return fmt.Errorf("%w: tab %s focused_stack_id %q not found in layout", ErrValidation, tab.ID, tab.FocusedStackID)
		}
	}

	return nil
}

func validateResource(res Resource) error {
	if err := ValidateResourceID(res.ID); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	kind, err := ParseSurfaceKind(string(res.Kind))
	if err != nil {
		return fmt.Errorf("%w: resource %s %v", ErrValidation, res.ID, err)
	}
	//exhaustive:enforce
	switch kind {
	case SurfaceTerminal:
		if res.Terminal == nil || res.Webview != nil || res.VSCode != nil || res.GUI != nil {
			return fmt.Errorf("%w: resource %s terminal payload mismatch", ErrValidation, res.ID)
		}
		if err := hexomux.ValidateMuxID(res.Terminal.MuxID); err != nil {
			return fmt.Errorf("%w: resource %s mux_id %v", ErrValidation, res.ID, err)
		}
		if res.Terminal.TerminalID == 0 {
			return fmt.Errorf("%w: resource %s terminal_id must be non-zero", ErrValidation, res.ID)
		}
	case SurfaceWebview:
		if res.Webview == nil || res.Terminal != nil || res.VSCode != nil || res.GUI != nil {
			return fmt.Errorf("%w: resource %s webview payload mismatch", ErrValidation, res.ID)
		}
	case SurfaceVSCode:
		if res.VSCode == nil || res.Terminal != nil || res.Webview != nil || res.GUI != nil {
			return fmt.Errorf("%w: resource %s vscode payload mismatch", ErrValidation, res.ID)
		}
	case SurfaceGUI:
		if res.GUI == nil || res.Terminal != nil || res.Webview != nil || res.VSCode != nil {
			return fmt.Errorf("%w: resource %s gui payload mismatch", ErrValidation, res.ID)
		}
	}
	return nil
}

func validateLayoutNode(
	node *LayoutNode,
	tabID string,
	surfaces map[string]Surface,
	placedSurfaces map[string]string,
	seenStacks map[string]string,
	tabStacks map[string]struct{},
) error {
	if node == nil {
		return fmt.Errorf("%w: tab %s contains nil layout node", ErrValidation, tabID)
	}
	nodeType, err := ParseLayoutNodeType(string(node.Type))
	if err != nil {
		return fmt.Errorf("%w: tab %s %v", ErrValidation, tabID, err)
	}
	//exhaustive:enforce
	switch nodeType {
	case LayoutStack:
		if err := ValidateStackID(node.ID); err != nil {
			return fmt.Errorf("%w: tab %s stack id %v", ErrValidation, tabID, err)
		}
		if prevTab, dup := seenStacks[node.ID]; dup {
			return fmt.Errorf("%w: duplicate stack id %s across tabs (%s and %s)", ErrValidation, node.ID, prevTab, tabID)
		}
		seenStacks[node.ID] = tabID
		tabStacks[node.ID] = struct{}{}
		if len(node.SurfaceIDs) == 0 {
			return fmt.Errorf("%w: stack %s in tab %s has empty surface_ids", ErrValidation, node.ID, tabID)
		}
		activeFound := false
		for _, sfcID := range node.SurfaceIDs {
			if err := ValidateSurfaceID(sfcID); err != nil {
				return fmt.Errorf("%w: stack %s %v", ErrValidation, node.ID, err)
			}
			if _, ok := surfaces[sfcID]; !ok {
				return fmt.Errorf("%w: stack %s references missing surface %s", ErrValidation, node.ID, sfcID)
			}
			if prevStack, dup := placedSurfaces[sfcID]; dup {
				return fmt.Errorf("%w: surface %s placed in multiple stacks (%s and %s)", ErrValidation, sfcID, prevStack, node.ID)
			}
			placedSurfaces[sfcID] = node.ID
			if sfcID == node.ActiveSurfaceID {
				activeFound = true
			}
		}
		if !activeFound {
			return fmt.Errorf("%w: stack %s active_surface_id %q not in surface_ids", ErrValidation, node.ID, node.ActiveSurfaceID)
		}
	case LayoutSplit:
		if _, err := ParseSplitDir(string(node.Dir)); err != nil {
			return fmt.Errorf("%w: tab %s split %v", ErrValidation, tabID, err)
		}
		if len(node.Children) < 2 {
			return fmt.Errorf("%w: tab %s split node must have >= 2 children", ErrValidation, tabID)
		}
		if len(node.Weights) != len(node.Children) {
			return fmt.Errorf("%w: tab %s split weights len %d != children len %d", ErrValidation, tabID, len(node.Weights), len(node.Children))
		}
		var sum float64
		for i, w := range node.Weights {
			if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
				return fmt.Errorf("%w: tab %s split weight[%d]=%v must be finite > 0", ErrValidation, tabID, i, w)
			}
			sum += w
		}
		if math.Abs(sum-1.0) > weightSumTolerance {
			return fmt.Errorf("%w: tab %s split weights sum to %v (want 1.0)", ErrValidation, tabID, sum)
		}
		for _, child := range node.Children {
			if err := validateLayoutNode(child, tabID, surfaces, placedSurfaces, seenStacks, tabStacks); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasUnsafeControlOnly(s string) bool {
	if strings.ContainsRune(s, '\x00') {
		return true
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}
