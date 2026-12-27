package gridstore

import (
	"errors"
	"fmt"
	"math"
)

var (
	ErrLayoutNotFound = errors.New("gridstore: layout target not found")
	ErrLayoutInvalid  = errors.New("gridstore: invalid layout operation")
)

// DFSStacks returns all stack nodes in a layout tree in deterministic DFS order.
func DFSStacks(root *LayoutNode) []*LayoutNode {
	if root == nil {
		return nil
	}
	var out []*LayoutNode
	walkStacks(root, func(st *LayoutNode) {
		out = append(out, st)
	})
	return out
}

func walkStacks(node *LayoutNode, fn func(*LayoutNode)) {
	if node == nil {
		return
	}
	//exhaustive:enforce
	switch node.Type {
	case LayoutStack:
		fn(node)
	case LayoutSplit:
		for _, child := range node.Children {
			walkStacks(child, fn)
		}
	}
}

// DFSSurfaces returns all surface IDs across a layout tree in deterministic DFS order.
func DFSSurfaces(root *LayoutNode) []string {
	stacks := DFSStacks(root)
	var out []string
	for _, st := range stacks {
		out = append(out, st.SurfaceIDs...)
	}
	return out
}

// FindStack locates a stack node by ID within root.
func FindStack(root *LayoutNode, stackID string) *LayoutNode {
	if root == nil || stackID == "" {
		return nil
	}
	for _, st := range DFSStacks(root) {
		if st.ID == stackID {
			return st
		}
	}
	return nil
}

// FindSurfaceStack locates the stack node containing surfaceID within root.
func FindSurfaceStack(root *LayoutNode, surfaceID string) *LayoutNode {
	if root == nil || surfaceID == "" {
		return nil
	}
	for _, st := range DFSStacks(root) {
		for _, id := range st.SurfaceIDs {
			if id == surfaceID {
				return st
			}
		}
	}
	return nil
}

// NormalizeWeights scales positive finite weights so they sum to 1.0.
func NormalizeWeights(weights []float64) ([]float64, error) {
	if len(weights) < 2 {
		return nil, fmt.Errorf("%w: need at least 2 weights", ErrLayoutInvalid)
	}
	var sum float64
	for i, w := range weights {
		if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
			return nil, fmt.Errorf("%w: weight[%d]=%v must be finite > 0", ErrLayoutInvalid, i, w)
		}
		sum += w
	}
	out := make([]float64, len(weights))
	var accum float64
	for i := 0; i < len(weights)-1; i++ {
		out[i] = weights[i] / sum
		accum += out[i]
	}
	out[len(weights)-1] = 1.0 - accum
	if out[len(weights)-1] <= 0 {
		// Guard against floating-point edge cases by falling back to equal weights.
		equal := 1.0 / float64(len(weights))
		for i := range out {
			out[i] = equal
		}
	}
	return out, nil
}

// InsertIntoStack adds surfaceID to targetStackID (or the focused/first stack,
// or creates a root stack if tab.Layout == nil) at index (-1 appends).
func InsertIntoStack(tab *Tab, targetStackID, surfaceID string, index int) error {
	if tab == nil {
		return fmt.Errorf("%w: nil tab", ErrLayoutInvalid)
	}
	if err := ValidateSurfaceID(surfaceID); err != nil {
		return err
	}
	if tab.Layout == nil {
		stkID := targetStackID
		if stkID == "" {
			stkID = NewStackID()
		} else if err := ValidateStackID(stkID); err != nil {
			return err
		}
		tab.Layout = &LayoutNode{
			Type:            LayoutStack,
			ID:              stkID,
			ActiveSurfaceID: surfaceID,
			SurfaceIDs:      []string{surfaceID},
		}
		tab.FocusedStackID = stkID
		return nil
	}

	var stack *LayoutNode
	if targetStackID != "" {
		stack = FindStack(tab.Layout, targetStackID)
		if stack == nil {
			return fmt.Errorf("%w: stack %s not in tab %s", ErrLayoutNotFound, targetStackID, tab.ID)
		}
	} else {
		stack = FindStack(tab.Layout, tab.FocusedStackID)
		if stack == nil {
			stacks := DFSStacks(tab.Layout)
			if len(stacks) == 0 {
				return fmt.Errorf("%w: tab %s has no stack", ErrLayoutNotFound, tab.ID)
			}
			stack = stacks[0]
		}
	}

	if index < 0 || index >= len(stack.SurfaceIDs) {
		stack.SurfaceIDs = append(stack.SurfaceIDs, surfaceID)
	} else {
		next := make([]string, 0, len(stack.SurfaceIDs)+1)
		next = append(next, stack.SurfaceIDs[:index]...)
		next = append(next, surfaceID)
		next = append(next, stack.SurfaceIDs[index:]...)
		stack.SurfaceIDs = next
	}
	stack.ActiveSurfaceID = surfaceID
	tab.FocusedStackID = stack.ID
	return nil
}

// SplitStack splits targetStackID (or focused stack) along dir, creating a new
// sibling stack holding newSurfaceID. ratio in (0, 1) sets the new stack's
// fraction (<=0 or >=1 defaults to 0.5). Returns the created stack ID.
func SplitStack(tab *Tab, targetStackID string, dir SplitDir, after bool, ratio float64, newSurfaceID string) (string, error) {
	if tab == nil {
		return "", fmt.Errorf("%w: nil tab", ErrLayoutInvalid)
	}
	if _, err := ParseSplitDir(string(dir)); err != nil {
		return "", err
	}
	if err := ValidateSurfaceID(newSurfaceID); err != nil {
		return "", err
	}
	if tab.Layout == nil {
		if targetStackID != "" {
			return "", fmt.Errorf("%w: stack %s not in empty tab %s", ErrLayoutNotFound, targetStackID, tab.ID)
		}
		if err := InsertIntoStack(tab, "", newSurfaceID, -1); err != nil {
			return "", err
		}
		return tab.FocusedStackID, nil
	}

	stkID := targetStackID
	if stkID == "" {
		stkID = tab.FocusedStackID
	}
	if FindStack(tab.Layout, stkID) == nil {
		stacks := DFSStacks(tab.Layout)
		if targetStackID != "" || len(stacks) == 0 {
			return "", fmt.Errorf("%w: stack %q not in tab %s", ErrLayoutNotFound, targetStackID, tab.ID)
		}
		stkID = stacks[0].ID
	}

	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	newStackID := NewStackID()
	newStack := &LayoutNode{
		Type:            LayoutStack,
		ID:              newStackID,
		ActiveSurfaceID: newSurfaceID,
		SurfaceIDs:      []string{newSurfaceID},
	}

	replaced, ok := replaceNode(tab.Layout, stkID, func(target *LayoutNode) *LayoutNode {
		if after {
			return &LayoutNode{
				Type:     LayoutSplit,
				Dir:      dir,
				Weights:  []float64{1.0 - ratio, ratio},
				Children: []*LayoutNode{target, newStack},
			}
		}
		return &LayoutNode{
			Type:     LayoutSplit,
			Dir:      dir,
			Weights:  []float64{ratio, 1.0 - ratio},
			Children: []*LayoutNode{newStack, target},
		}
	})
	if !ok {
		return "", fmt.Errorf("%w: stack %s not found", ErrLayoutNotFound, stkID)
	}
	tab.Layout = replaced
	tab.FocusedStackID = newStackID
	return newStackID, nil
}

func replaceNode(node *LayoutNode, stackID string, fn func(*LayoutNode) *LayoutNode) (*LayoutNode, bool) {
	if node == nil {
		return nil, false
	}
	//exhaustive:enforce
	switch node.Type {
	case LayoutStack:
		if node.ID == stackID {
			return fn(node), true
		}
		return node, false
	case LayoutSplit:
		for i, ch := range node.Children {
			next, ok := replaceNode(ch, stackID, fn)
			if ok {
				node.Children[i] = next
				return node, true
			}
		}
		return node, false
	}
	return node, false
}

// DetachSurface removes surfaceID from tab.Layout, pruning empty stacks,
// collapsing single-child splits upward, normalizing remaining split weights,
// and repairing FocusedStackID.
func DetachSurface(tab *Tab, surfaceID string) (bool, error) {
	if tab == nil {
		return false, fmt.Errorf("%w: nil tab", ErrLayoutInvalid)
	}
	if tab.Layout == nil {
		return false, nil
	}
	next, removed, err := detachFromNode(tab.Layout, surfaceID)
	if err != nil || !removed {
		return removed, err
	}
	tab.Layout = next
	if tab.Layout == nil {
		tab.FocusedStackID = ""
		return true, nil
	}
	if FindStack(tab.Layout, tab.FocusedStackID) == nil {
		stacks := DFSStacks(tab.Layout)
		if len(stacks) > 0 {
			tab.FocusedStackID = stacks[0].ID
		} else {
			tab.FocusedStackID = ""
		}
	}
	return true, nil
}

func detachFromNode(node *LayoutNode, surfaceID string) (*LayoutNode, bool, error) {
	if node == nil {
		return nil, false, nil
	}
	//exhaustive:enforce
	switch node.Type {
	case LayoutStack:
		idx := -1
		for i, id := range node.SurfaceIDs {
			if id == surfaceID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return node, false, nil
		}
		nextIDs := make([]string, 0, len(node.SurfaceIDs)-1)
		nextIDs = append(nextIDs, node.SurfaceIDs[:idx]...)
		nextIDs = append(nextIDs, node.SurfaceIDs[idx+1:]...)
		if len(nextIDs) == 0 {
			return nil, true, nil
		}
		node.SurfaceIDs = nextIDs
		if node.ActiveSurfaceID == surfaceID {
			sel := idx
			if sel >= len(nextIDs) {
				sel = len(nextIDs) - 1
			}
			node.ActiveSurfaceID = nextIDs[sel]
		}
		return node, true, nil

	case LayoutSplit:
		for i, child := range node.Children {
			nextChild, removed, err := detachFromNode(child, surfaceID)
			if err != nil {
				return nil, false, err
			}
			if !removed {
				continue
			}
			if nextChild != nil {
				node.Children[i] = nextChild
				return node, true, nil
			}
			// Child stack emptied -> remove child i and its weight.
			newChildren := make([]*LayoutNode, 0, len(node.Children)-1)
			newChildren = append(newChildren, node.Children[:i]...)
			newChildren = append(newChildren, node.Children[i+1:]...)
			if len(newChildren) == 0 {
				return nil, true, nil
			}
			if len(newChildren) == 1 {
				// Collapse single-child split upward.
				return newChildren[0], true, nil
			}
			newWeights := make([]float64, 0, len(node.Weights)-1)
			newWeights = append(newWeights, node.Weights[:i]...)
			newWeights = append(newWeights, node.Weights[i+1:]...)
			norm, err := NormalizeWeights(newWeights)
			if err != nil {
				return nil, false, err
			}
			node.Children = newChildren
			node.Weights = norm
			return node, true, nil
		}
		return node, false, nil
	}
	return node, false, nil
}

// MoveSurface atomically moves surfaceID from its current tab/stack into
// targetTabID (and optional targetStackID, or focused/first/new stack) at index
// (-1 appends) within doc without touching any backing resource or PTY.
func MoveSurface(doc *WorkspaceDoc, surfaceID, targetTabID, targetStackID string, index int) error {
	if doc == nil {
		return fmt.Errorf("%w: nil workspace doc", ErrLayoutInvalid)
	}
	if _, ok := doc.Surfaces[surfaceID]; !ok {
		return fmt.Errorf("%w: surface %s not found", ErrLayoutNotFound, surfaceID)
	}
	targetTab, ok := doc.Tabs[targetTabID]
	if !ok {
		return fmt.Errorf("%w: target tab %s not found", ErrLayoutNotFound, targetTabID)
	}
	if targetStackID != "" && targetTab.Layout != nil && FindStack(targetTab.Layout, targetStackID) == nil {
		return fmt.Errorf("%w: target stack %s not in tab %s", ErrLayoutNotFound, targetStackID, targetTabID)
	}

	var sourceTabID string
	var srcStack *LayoutNode
	for _, tabID := range doc.TabOrder {
		tab := doc.Tabs[tabID]
		if st := FindSurfaceStack(tab.Layout, surfaceID); st != nil {
			sourceTabID = tabID
			srcStack = st
			break
		}
	}
	if sourceTabID == "" {
		return fmt.Errorf("%w: surface %s is not placed in any tab", ErrLayoutNotFound, surfaceID)
	}

	// Moving the sole surface in a stack back to its own stack is a no-op
	// (detaching first would prune targetStackID and fail with ErrLayoutNotFound).
	if sourceTabID == targetTabID && len(srcStack.SurfaceIDs) == 1 &&
		(targetStackID == srcStack.ID || (targetStackID == "" && targetTab.FocusedStackID == srcStack.ID)) {
		return ValidateWorkspace(*doc)
	}

	srcTab := doc.Tabs[sourceTabID]
	if _, err := DetachSurface(&srcTab, surfaceID); err != nil {
		return err
	}
	doc.Tabs[sourceTabID] = srcTab

	dstTab := doc.Tabs[targetTabID]
	if err := InsertIntoStack(&dstTab, targetStackID, surfaceID, index); err != nil {
		return err
	}
	doc.Tabs[targetTabID] = dstTab
	return ValidateWorkspace(*doc)
}

// ReorderStackSurfaces updates the ordering of surfaces inside stackID.
func ReorderStackSurfaces(tab *Tab, stackID string, surfaceIDs []string) error {
	if tab == nil {
		return fmt.Errorf("%w: nil tab", ErrLayoutInvalid)
	}
	st := FindStack(tab.Layout, stackID)
	if st == nil {
		return fmt.Errorf("%w: stack %s not found", ErrLayoutNotFound, stackID)
	}
	if len(surfaceIDs) != len(st.SurfaceIDs) {
		return fmt.Errorf("%w: surface count mismatch (%d vs %d)", ErrLayoutInvalid, len(surfaceIDs), len(st.SurfaceIDs))
	}
	existing := make(map[string]struct{}, len(st.SurfaceIDs))
	for _, id := range st.SurfaceIDs {
		existing[id] = struct{}{}
	}
	seen := make(map[string]struct{}, len(surfaceIDs))
	for _, id := range surfaceIDs {
		if _, ok := existing[id]; !ok {
			return fmt.Errorf("%w: surface %s not in stack %s", ErrLayoutInvalid, id, stackID)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("%w: duplicate surface %s in reorder", ErrLayoutInvalid, id)
		}
		seen[id] = struct{}{}
	}
	st.SurfaceIDs = append([]string(nil), surfaceIDs...)
	return nil
}

// SetSplitWeights updates and normalizes the weights of the SplitNode reached
// by child-index path (empty path addresses the tab root).
func SetSplitWeights(tab *Tab, path []int, weights []float64) error {
	if tab == nil || tab.Layout == nil {
		return fmt.Errorf("%w: tab has no layout", ErrLayoutNotFound)
	}
	cur := tab.Layout
	for depth, idx := range path {
		if cur.Type != LayoutSplit {
			return fmt.Errorf("%w: node at depth %d is not a split", ErrLayoutInvalid, depth)
		}
		if idx < 0 || idx >= len(cur.Children) {
			return fmt.Errorf("%w: child index %d out of range at depth %d", ErrLayoutInvalid, idx, depth)
		}
		cur = cur.Children[idx]
	}
	if cur.Type != LayoutSplit {
		return fmt.Errorf("%w: target node is not a split", ErrLayoutInvalid)
	}
	if len(weights) != len(cur.Children) {
		return fmt.Errorf("%w: weight count %d != children count %d", ErrLayoutInvalid, len(weights), len(cur.Children))
	}
	norm, err := NormalizeWeights(weights)
	if err != nil {
		return err
	}
	cur.Weights = norm
	return nil
}

// SelectSurface sets the stack's ActiveSurfaceID and tab's FocusedStackID to surfaceID.
func SelectSurface(tab *Tab, surfaceID string) error {
	if tab == nil || tab.Layout == nil {
		return fmt.Errorf("%w: tab has no layout", ErrLayoutNotFound)
	}
	st := FindSurfaceStack(tab.Layout, surfaceID)
	if st == nil {
		return fmt.Errorf("%w: surface %s not in tab %s", ErrLayoutNotFound, surfaceID, tab.ID)
	}
	st.ActiveSurfaceID = surfaceID
	tab.FocusedStackID = st.ID
	return nil
}

// FocusStack sets tab.FocusedStackID to stackID after confirming it exists in tab.Layout.
func FocusStack(tab *Tab, stackID string) error {
	if tab == nil || tab.Layout == nil {
		return fmt.Errorf("%w: tab has no layout", ErrLayoutNotFound)
	}
	if FindStack(tab.Layout, stackID) == nil {
		return fmt.Errorf("%w: stack %s not in tab %s", ErrLayoutNotFound, stackID, tab.ID)
	}
	tab.FocusedStackID = stackID
	return nil
}
