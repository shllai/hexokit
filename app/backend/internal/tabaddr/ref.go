package tabaddr

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"hexokit/internal/hosts"
	"hexokit/internal/layoutspec"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"
)

// RefKind is the closed set of target reference shapes ParseRef produces.
type RefKind string

const (
	RefURL            RefKind = "url"
	RefHostShort      RefKind = "host-short"
	RefWorkspaceShort RefKind = "workspace-short"
	RefBare           RefKind = "bare"
)

var validRefKinds = map[RefKind]bool{
	RefURL:            true,
	RefHostShort:      true,
	RefWorkspaceShort: true,
	RefBare:           true,
}

// ParseRefKind parses a raw string into the closed RefKind set.
func ParseRefKind(s string) (RefKind, error) {
	k := RefKind(s)
	if !validRefKinds[k] {
		return "", fmt.Errorf("invalid ref kind %q", s)
	}
	return k, nil
}

// String returns the wire string value of RefKind.
func (k RefKind) String() string {
	return string(k)
}

// Ref is a parsed universal CLI tab/pane reference.
type Ref struct {
	Kind      RefKind // RefURL | RefHostShort | RefWorkspaceShort | RefBare
	Origin    string  // normalized "https://hk-loom2.tail1234.ts.net" (RefURL only)
	Host      string  // hosts.yaml lookup token (RefHostShort) or lowercased hostname (RefURL)
	Server    string  // tmux server name or Grid workspace slug
	WindowID  string  // "@N" or ""
	PaneID    string  // "%N" or ""
	Surface   string  // "web" | "tty" | "code" | "gui" | "terminal" | "webview" | "vscode" | ""
	Index     int     // 1-based web tab slot; 0 = absent
	TabID     string  // Grid "tab_<ulid>" or ""
	SurfaceID string  // Grid "sfc_<ulid>" or ""
	IsGrid    bool    // true when Grid prefixed ULID tokens are present
}

// ParseRef parses canonical tab URLs, slash-shorthand addresses, and bare
// tab/pane forms into a Ref without performing any I/O or subprocess calls.
func ParseRef(raw string) (Ref, error) {
	if raw == "" {
		return Ref{Kind: RefBare}, nil
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return Ref{}, fmt.Errorf("invalid tab reference %q: contains whitespace or control characters", raw)
		}
	}

	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return parseURLRef(raw)
	}
	if strings.Contains(raw, "://") {
		return Ref{}, fmt.Errorf("invalid tab reference %q: URL must use http:// or https://", raw)
	}
	return parseShorthandOrBareRef(raw)
}

func parseURLRef(raw string) (Ref, error) {
	// Split the optional fragment before net/url.Parse runs: Go's url.Parse
	// treats `#%7` as an invalid percent-escape and unescapes `#%12` into a
	// control byte instead of keeping the literal pane token.
	baseRaw := raw
	var paneID, surface, surfaceID string
	var index int
	var hasGridFrag bool
	if hash := strings.IndexByte(raw, '#'); hash >= 0 {
		baseRaw = raw[:hash]
		frag := raw[hash+1:]
		if frag == "" {
			return Ref{}, fmt.Errorf("invalid tab URL %q: empty fragment", raw)
		}
		switch {
		case strings.HasPrefix(frag, "%"):
			if !tmux.ValidPaneID(frag) {
				return Ref{}, fmt.Errorf("invalid tab URL %q: fragment must be #%s, #<surface>, or #web/<n>", raw, "%N")
			}
			paneID = frag
		case strings.HasPrefix(frag, "sfc_"):
			if !isValidPrefixedULID("sfc_", frag) {
				return Ref{}, fmt.Errorf("invalid tab URL %q: invalid Grid surface ID %q", raw, frag)
			}
			surfaceID = frag
			hasGridFrag = true
		default:
			var err error
			surface, index, hasGridFrag, err = parseSurfaceFragmentOrGrid(frag)
			if err != nil {
				return Ref{}, fmt.Errorf("invalid tab URL %q: %w", raw, err)
			}
		}
	}

	normOrigin, err := hosts.NormalizeOrigin(baseRaw)
	if err != nil {
		return Ref{}, fmt.Errorf("invalid tab URL %q: %w", raw, err)
	}
	u, err := url.Parse(baseRaw)
	if err != nil {
		return Ref{}, fmt.Errorf("invalid tab URL %q: %w", raw, err)
	}
	if u.RawQuery != "" || strings.Contains(baseRaw, "?") {
		return Ref{}, fmt.Errorf("invalid tab URL %q: query strings are not allowed", raw)
	}

	escPath := u.EscapedPath()
	if !strings.HasPrefix(escPath, "/") {
		return Ref{}, fmt.Errorf("invalid tab URL %q: expected path /workspace/{workspace}/{tab_id} or /{server}/{window}", raw)
	}
	segs := strings.Split(escPath[1:], "/")
	var (
		serverSeg    string
		winSeg       string
		gridPrefixed bool
	)
	switch len(segs) {
	case 2:
		if segs[0] == "" || segs[1] == "" {
			return Ref{}, fmt.Errorf("invalid tab URL %q: expected path /workspace/{workspace}/{tab_id} or /{server}/{window}", raw)
		}
		serverSeg, winSeg = segs[0], segs[1]
	case 3:
		if (segs[0] != "workspace" && segs[0] != "grid") || segs[1] == "" || segs[2] == "" {
			return Ref{}, fmt.Errorf("invalid tab URL %q: expected /workspace/{workspace}/{tab_id} or /grid/{workspace}/{tab_id}", raw)
		}
		serverSeg, winSeg = segs[1], segs[2]
		gridPrefixed = true
	default:
		return Ref{}, fmt.Errorf("invalid tab URL %q: expected /workspace/{workspace}/{tab_id} or /{server}/{window}", raw)
	}

	server, err := url.PathUnescape(serverSeg)
	if err != nil {
		return Ref{}, fmt.Errorf("invalid tab URL %q: invalid server segment: %w", raw, err)
	}
	winRaw, err := url.PathUnescape(winSeg)
	if err != nil {
		return Ref{}, fmt.Errorf("invalid tab URL %q: invalid window segment: %w", raw, err)
	}

	if strings.HasPrefix(winRaw, "tab_") || gridPrefixed {
		if !isValidPrefixedULID("tab_", winRaw) {
			return Ref{}, fmt.Errorf("invalid tab URL %q: invalid Grid tab ID %q", raw, winRaw)
		}
		if !isValidGridWorkspaceSeg(server) {
			return Ref{}, fmt.Errorf("invalid tab URL %q: invalid workspace slug %q", raw, server)
		}
		return Ref{
			Kind:      RefURL,
			Origin:    normOrigin,
			Host:      strings.ToLower(u.Hostname()),
			Server:    server,
			PaneID:    paneID,
			Surface:   surface,
			Index:     index,
			TabID:     winRaw,
			SurfaceID: surfaceID,
			IsGrid:    true,
		}, nil
	}

	if hasGridFrag {
		return Ref{}, fmt.Errorf("invalid tab URL %q: Grid fragment requires Grid tab_<ulid> path", raw)
	}
	if msg := validate.ValidateServerName(server); msg != "" {
		return Ref{}, fmt.Errorf("invalid tab URL %q: %s", raw, msg)
	}

	windowID := winRaw
	if !strings.HasPrefix(windowID, "@") {
		windowID = "@" + windowID
	}
	if msg := validate.ValidateWindowID(windowID, "Window ID"); msg != "" {
		return Ref{}, fmt.Errorf("invalid tab URL %q: %s", raw, msg)
	}

	return Ref{
		Kind:     RefURL,
		Origin:   normOrigin,
		Host:     strings.ToLower(u.Hostname()),
		Server:   server,
		WindowID: windowID,
		PaneID:   paneID,
		Surface:  surface,
		Index:    index,
	}, nil
}

func parseSurfaceFragmentOrGrid(frag string) (string, int, bool, error) {
	segs := strings.Split(frag, "/")
	switch len(segs) {
	case 1:
		if layoutspec.IsSurface(segs[0]) {
			return segs[0], 0, false, nil
		}
		switch segs[0] {
		case "terminal", "webview", "vscode":
			return segs[0], 0, true, nil
		}
		return "", 0, false, fmt.Errorf("fragment %q must be #%s, #<surface>, or #web/<n>", frag, "%N")
	case 2:
		if segs[0] != "web" {
			return "", 0, false, fmt.Errorf("only #web carries an /<n> index in fragment %q", frag)
		}
		if !isASCIIDigits(segs[1]) {
			return "", 0, false, fmt.Errorf("web fragment index in %q must be 1..%d", frag, tmux.MaxWebTabs)
		}
		n, err := strconv.Atoi(segs[1])
		if err != nil || n < 1 || n > tmux.MaxWebTabs {
			return "", 0, false, fmt.Errorf("web fragment index in %q out of range 1..%d", frag, tmux.MaxWebTabs)
		}
		return "web", n, false, nil
	default:
		return "", 0, false, fmt.Errorf("invalid fragment %q", frag)
	}
}

func isASCIIDigits(s string) bool {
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

func parseShorthandOrBareRef(raw string) (Ref, error) {
	// Split optional #fragment for Grid shorthand (e.g. hexokit/tab_...#sfc_... or tab_...#web/2).
	baseRaw := raw
	var fragPane, fragSurface, fragSurfaceID string
	var fragIndex int
	if hash := strings.IndexByte(raw, '#'); hash >= 0 {
		baseRaw = raw[:hash]
		frag := raw[hash+1:]
		if frag == "" || baseRaw == "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: empty base or fragment", raw)
		}
		switch {
		case strings.HasPrefix(frag, "%"):
			if !tmux.ValidPaneID(frag) {
				return Ref{}, fmt.Errorf("invalid tab address %q: invalid pane fragment %q", raw, frag)
			}
			fragPane = frag
		case strings.HasPrefix(frag, "sfc_"):
			if !isValidPrefixedULID("sfc_", frag) {
				return Ref{}, fmt.Errorf("invalid tab address %q: invalid surface id %q", raw, frag)
			}
			fragSurfaceID = frag
		default:
			var err error
			fragSurface, fragIndex, _, err = parseSurfaceFragmentOrGrid(frag)
			if err != nil {
				return Ref{}, fmt.Errorf("invalid tab address %q: %w", raw, err)
			}
		}
	}

	segments := strings.Split(baseRaw, "/")
	for _, seg := range segments {
		if seg == "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: empty segment", raw)
		}
	}

	pivotIdx := -1
	pivotCount := 0
	for i, seg := range segments {
		if isPivotSegment(seg) {
			pivotIdx = i
			pivotCount++
		}
	}
	if pivotCount > 1 {
		return Ref{}, fmt.Errorf("invalid tab address %q: multiple window or pane IDs", raw)
	}
	if pivotCount == 0 {
		if fragPane != "" || fragSurface != "" || fragSurfaceID != "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: fragment requires a tab pivot", raw)
		}
		a, err := Parse(raw)
		if err != nil {
			return Ref{}, err
		}
		return Ref{
			Kind:     RefBare,
			WindowID: a.WindowID,
			Surface:  a.Surface,
			Index:    a.Index,
		}, nil
	}

	if pivotIdx > 2 {
		return Ref{}, fmt.Errorf("invalid tab address %q: too many prefix segments (want [host/]{server}/%s)", raw, segments[pivotIdx])
	}

	pivot := segments[pivotIdx]
	isGridPivot := isValidPrefixedULID("tab_", pivot) || isValidPrefixedULID("sfc_", pivot)

	var ref Ref
	switch pivotIdx {
	case 0:
		ref.Kind = RefBare
	case 1:
		if isGridPivot {
			if !isValidGridWorkspaceSeg(segments[0]) {
				return Ref{}, fmt.Errorf("invalid tab address %q: invalid workspace slug %q", raw, segments[0])
			}
		} else if msg := validate.ValidateServerName(segments[0]); msg != "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: %s", raw, msg)
		}
		ref.Kind = RefWorkspaceShort
		ref.Server = segments[0]
	case 2:
		if msg := hosts.ValidateName(segments[0]); msg != "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: %s", raw, msg)
		}
		if isGridPivot {
			if !isValidGridWorkspaceSeg(segments[1]) {
				return Ref{}, fmt.Errorf("invalid tab address %q: invalid workspace slug %q", raw, segments[1])
			}
		} else if msg := validate.ValidateServerName(segments[1]); msg != "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: %s", raw, msg)
		}
		ref.Kind = RefHostShort
		ref.Host = segments[0]
		ref.Server = segments[1]
	}

	if isValidPrefixedULID("sfc_", pivot) {
		if pivotIdx < len(segments)-1 || fragPane != "" || fragSurface != "" || fragSurfaceID != "" {
			return Ref{}, fmt.Errorf("invalid tab address %q: surface ID %s cannot carry extra suffixes", raw, pivot)
		}
		ref.SurfaceID = pivot
		ref.IsGrid = true
		return ref, nil
	}

	if isValidPrefixedULID("tab_", pivot) {
		ref.TabID = pivot
		ref.IsGrid = true
		ref.PaneID = fragPane
		ref.Surface = fragSurface
		ref.Index = fragIndex
		ref.SurfaceID = fragSurfaceID
		if pivotIdx < len(segments)-1 {
			if fragPane != "" || fragSurface != "" || fragSurfaceID != "" {
				return Ref{}, fmt.Errorf("invalid tab address %q: cannot mix slash surface and #fragment", raw)
			}
			tail := strings.Join(segments[pivotIdx+1:], "/")
			if isValidPrefixedULID("sfc_", tail) {
				ref.SurfaceID = tail
			} else {
				s, idx, _, err := parseSurfaceFragmentOrGrid(tail)
				if err != nil {
					return Ref{}, fmt.Errorf("invalid tab address %q: %w", raw, err)
				}
				ref.Surface = s
				ref.Index = idx
			}
		}
		return ref, nil
	}

	if fragPane != "" || fragSurface != "" || fragSurfaceID != "" {
		return Ref{}, fmt.Errorf("invalid tab address %q: unexpected #fragment on shorthand ref", raw)
	}
	if strings.HasPrefix(pivot, "%") {
		if pivotIdx < len(segments)-1 {
			return Ref{}, fmt.Errorf("invalid tab address %q: pane ID %s cannot carry a surface suffix", raw, pivot)
		}
		ref.PaneID = pivot
		return ref, nil
	}

	tail := strings.Join(segments[pivotIdx:], "/")
	a, err := Parse(tail)
	if err != nil {
		return Ref{}, fmt.Errorf("invalid tab address %q: %w", raw, err)
	}
	ref.WindowID = a.WindowID
	ref.Surface = a.Surface
	ref.Index = a.Index
	return ref, nil
}

func isPivotSegment(seg string) bool {
	return validate.ValidateWindowID(seg, "Window ID") == "" ||
		tmux.ValidPaneID(seg) ||
		isValidPrefixedULID("tab_", seg) ||
		isValidPrefixedULID("sfc_", seg)
}

func isValidPrefixedULID(prefix, s string) bool {
	if !strings.HasPrefix(s, prefix) {
		return false
	}
	body := s[len(prefix):]
	if len(body) != 26 {
		return false
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'H') || c == 'J' || c == 'K' || c == 'M' || c == 'N' || (c >= 'P' && c <= 'T') || (c >= 'V' && c <= 'Z')) {
			return false
		}
	}
	return body[0] <= '7'
}

func isValidGridWorkspaceSeg(seg string) bool {
	if seg == "" || len(seg) > 64 || strings.Contains(seg, "..") {
		return false
	}
	if isValidPrefixedULID("ws_", seg) {
		return true
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		isFirst := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 {
			if !isFirst {
				return false
			}
		} else if !isFirst && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// LooksLikeRef reports whether raw looks like a tab/pane reference rather than
// a layout expression (used by `tab layout`'s 1-argument disambiguation).
func LooksLikeRef(raw string) bool {
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "@") || strings.HasPrefix(raw, "=") ||
		isValidPrefixedULID("tab_", raw) || isValidPrefixedULID("sfc_", raw) {
		return true
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	if strings.Contains(raw, "/") {
		for _, seg := range strings.Split(strings.SplitN(raw, "#", 2)[0], "/") {
			if isPivotSegment(seg) {
				return true
			}
		}
	}
	return false
}

// FormatCanonicalURL builds `<normalizedOrigin>/<server>/<N>[#<paneID>]`.
func FormatCanonicalURL(origin, server, windowID, paneID string) (string, error) {
	return FormatCanonicalSurfaceURL(origin, server, windowID, paneID, "", 0)
}

// FormatCanonicalSurfaceURL builds `<normalizedOrigin>/<server>/<N>[#<paneID> | #<surface>[/<n>]]`.
// paneID and surface are mutually exclusive; index is valid only when surface == "web".
func FormatCanonicalSurfaceURL(origin, server, windowID, paneID, surface string, index int) (string, error) {
	normOrigin, err := hosts.NormalizeOrigin(origin)
	if err != nil {
		return "", err
	}
	if msg := validate.ValidateServerName(server); msg != "" {
		return "", fmt.Errorf("invalid server name %q: %s", server, msg)
	}
	if msg := validate.ValidateWindowID(windowID, "Window ID"); msg != "" {
		return "", fmt.Errorf("%s", msg)
	}
	if paneID != "" && surface != "" {
		return "", fmt.Errorf("pane ID %q and surface %q are mutually exclusive", paneID, surface)
	}
	if surface == "" && index != 0 {
		return "", fmt.Errorf("surface index %d requires a surface", index)
	}
	out := normOrigin + "/" + server + "/" + strings.TrimPrefix(windowID, "@")
	if paneID != "" {
		if !tmux.ValidPaneID(paneID) {
			return "", fmt.Errorf("invalid pane ID %q: want %%N", paneID)
		}
		out += "#" + paneID
	} else if surface != "" {
		if !layoutspec.IsSurface(surface) {
			return "", fmt.Errorf("unknown surface %q", surface)
		}
		if index != 0 {
			if surface != "web" {
				return "", fmt.Errorf("only web surface supports an index (got %q/%d)", surface, index)
			}
			if index < 1 || index > tmux.MaxWebTabs {
				return "", fmt.Errorf("web tab index %d out of range 1..%d", index, tmux.MaxWebTabs)
			}
			out += "#" + surface + "/" + strconv.Itoa(index)
		} else {
			out += "#" + surface
		}
	}
	return out, nil
}

// FormatShort formats `[<host>/]<server>/<target>`, picking paneID when
// non-empty else windowID.
func FormatShort(host, server, windowID, paneID string) string {
	return FormatShortSurface(host, server, windowID, paneID, "", 0)
}

// FormatShortSurface formats `[<host>/]<server>/<target>`, picking paneID when
// non-empty else `<windowID>[/<surface>[/<n>]]`.
func FormatShortSurface(host, server, windowID, paneID, surface string, index int) string {
	target := paneID
	if target == "" {
		target = windowID
		if surface != "" {
			if index > 0 {
				target += "/" + surface + "/" + strconv.Itoa(index)
			} else {
				target += "/" + surface
			}
		}
	}
	if host != "" {
		return host + "/" + server + "/" + target
	}
	return server + "/" + target
}

func isGridSurfaceKind(s string) bool {
	switch s {
	case "terminal", "webview", "vscode", "gui":
		return true
	default:
		return false
	}
}

// FormatCanonicalGridURL builds `<normalizedOrigin>/workspace/{workspace_slug}/{tab_id}[#<surface_id>|<kind>]`.
func FormatCanonicalGridURL(origin, workspaceSlug, tabID, surfaceOrKind string) (string, error) {
	normOrigin, err := hosts.NormalizeOrigin(origin)
	if err != nil {
		return "", err
	}
	if !isValidGridWorkspaceSeg(workspaceSlug) {
		return "", fmt.Errorf("invalid workspace slug %q", workspaceSlug)
	}
	if !isValidPrefixedULID("tab_", tabID) {
		return "", fmt.Errorf("invalid Grid tab ID %q", tabID)
	}
	out := normOrigin + "/workspace/" + workspaceSlug + "/" + tabID
	if surfaceOrKind != "" {
		if !isValidPrefixedULID("sfc_", surfaceOrKind) && !isGridSurfaceKind(surfaceOrKind) {
			return "", fmt.Errorf("invalid Grid surface fragment %q", surfaceOrKind)
		}
		out += "#" + surfaceOrKind
	}
	return out, nil
}

// FormatShortGrid formats `[<host>/]<workspace_slug>/<tab_id>[#<surface_id>]`.
func FormatShortGrid(host, workspaceSlug, tabID, surfaceID string) string {
	target := tabID
	if surfaceID != "" {
		target += "#" + surfaceID
	}
	if host != "" {
		return host + "/" + workspaceSlug + "/" + target
	}
	return workspaceSlug + "/" + target
}
