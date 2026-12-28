// Package buildid owns the compile-time release channel enum and all
// channel-derived identity values (binary names, app home, ports, daemon
// sockets, autostart labels, Tailscale prefix, and desktop bundle metadata).
package buildid

import (
	"fmt"
	"slices"
	"sync"
)

// Channel identifies the build release channel.
type Channel string

const (
	ChannelStable Channel = "stable"
	ChannelGrid   Channel = "grid"
)

// rawChannel is stamped at link time via -X hexokit/internal/buildid.rawChannel=grid.
var rawChannel = string(ChannelStable)

var (
	mu            sync.RWMutex
	activeChannel Channel
)

func init() {
	ch, err := ParseChannel(rawChannel)
	if err != nil {
		panic(fmt.Sprintf("buildid: invalid rawChannel %q: %v", rawChannel, err))
	}
	activeChannel = ch
}

// ParseChannel parses a channel name. Empty string maps to ChannelStable.
func ParseChannel(s string) (Channel, error) {
	switch s {
	case "", string(ChannelStable):
		return ChannelStable, nil
	case string(ChannelGrid):
		return ChannelGrid, nil
	default:
		return "", fmt.Errorf("unknown build channel %q (want %q or %q)", s, ChannelStable, ChannelGrid)
	}
}

// Profile holds every channel-derived identity value for a build.
type Profile struct {
	Channel               Channel
	BinaryName            string
	ShortAlias            string
	CLIInvocationAliases  []string
	HomeName              string
	UseLegacyHomeFallback bool
	DaemonSocket          string
	DaemonSession         string
	DaemonCacheDir        string
	LaunchdLabel          string
	LaunchdStartLabel     string
	SystemdUnitName       string
	TailnetHostnamePrefix string
	TailnetFallbackHost   string
	DesktopProductName    string
	DesktopAppBundleName  string
	DesktopBundleID       string
	DesktopAssetPrefix    string
	DesktopLinuxEntryName string
	DesktopLinuxBinName   string
	DesktopLinuxIconName  string
	TarballPrefix         string
	IsPrereleaseChannel   bool
	PrereleaseMarker      string
}

var stableProfile = Profile{
	Channel:               ChannelStable,
	BinaryName:            "hexokit",
	ShortAlias:            "xk",
	CLIInvocationAliases:  []string{"xk", "rk", "run-kit"},
	HomeName:              "hexokit",
	UseLegacyHomeFallback: true,
	DaemonSocket:          "rk-daemon",
	DaemonSession:         "rk-daemon",
	DaemonCacheDir:        "rk",
	LaunchdLabel:          "ai.shll.hexokit.daemon",
	LaunchdStartLabel:     "ai.shll.hexokit.daemon-start",
	SystemdUnitName:       "hexokit-daemon.service",
	TailnetHostnamePrefix: "hk-",
	TailnetFallbackHost:   "hk-host",
	DesktopProductName:    "HexoKit",
	DesktopAppBundleName:  "HexoKit.app",
	DesktopBundleID:       "ai.shll.run-kit",
	DesktopAssetPrefix:    "hexokit-desktop-",
	DesktopLinuxEntryName: "hexokit-desktop.desktop",
	DesktopLinuxBinName:   "hexokit-desktop",
	DesktopLinuxIconName:  "hexokit-desktop",
	TarballPrefix:         "hexokit-",
	IsPrereleaseChannel:   false,
	PrereleaseMarker:      "",
}

var gridProfile = Profile{
	Channel:               ChannelGrid,
	BinaryName:            "hexokit-grid",
	ShortAlias:            "xk-grid",
	CLIInvocationAliases:  []string{"xk-grid"},
	HomeName:              "hexokit-grid",
	UseLegacyHomeFallback: false,
	DaemonSocket:          "rk-grid-daemon",
	DaemonSession:         "rk-grid-daemon",
	DaemonCacheDir:        "rk-grid",
	LaunchdLabel:          "hexokit-grid.daemon",
	LaunchdStartLabel:     "hexokit-grid.daemon-start",
	SystemdUnitName:       "hexokit-grid.daemon.service",
	TailnetHostnamePrefix: "hk-grid-",
	TailnetFallbackHost:   "hk-grid-host",
	DesktopProductName:    "HexoKit Grid",
	DesktopAppBundleName:  "HexoKit Grid.app",
	DesktopBundleID:       "ai.shll.hexokit.grid",
	DesktopAssetPrefix:    "hexokit-grid-desktop-",
	DesktopLinuxEntryName: "hexokit-grid-desktop.desktop",
	DesktopLinuxBinName:   "hexokit-grid-desktop",
	DesktopLinuxIconName:  "hexokit-grid-desktop",
	TarballPrefix:         "hexokit-grid-",
	IsPrereleaseChannel:   true,
	PrereleaseMarker:      "-grid.",
}

// For returns the Profile for ch.
func For(ch Channel) Profile {
	//exhaustive:enforce
	switch ch {
	case ChannelStable:
		p := stableProfile
		p.CLIInvocationAliases = slices.Clone(stableProfile.CLIInvocationAliases)
		return p
	case ChannelGrid:
		p := gridProfile
		p.CLIInvocationAliases = slices.Clone(gridProfile.CLIInvocationAliases)
		return p
	}
	panic(fmt.Sprintf("buildid: invalid channel %q", ch))
}

// Current returns the Profile for the active build channel.
func Current() Profile {
	mu.RLock()
	ch := activeChannel
	mu.RUnlock()
	return For(ch)
}

// OverrideForTest temporarily sets the active channel for tests and returns
// a restore function.
func OverrideForTest(ch Channel) func() {
	parsed, err := ParseChannel(string(ch))
	if err != nil {
		panic(fmt.Sprintf("buildid.OverrideForTest: %v", err))
	}
	mu.Lock()
	prev := activeChannel
	activeChannel = parsed
	mu.Unlock()
	return func() {
		mu.Lock()
		activeChannel = prev
		mu.Unlock()
	}
}
