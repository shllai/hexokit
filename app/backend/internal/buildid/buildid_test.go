package buildid

import (
	"slices"
	"testing"
)

func TestParseChannel(t *testing.T) {
	tests := []struct {
		in      string
		want    Channel
		wantErr bool
	}{
		{"", ChannelStable, false},
		{"stable", ChannelStable, false},
		{"grid", ChannelGrid, false},
		{"canary", "", true},
		{"GRID", "", true},
	}
	for _, tc := range tests {
		got, err := ParseChannel(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseChannel(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseChannel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProfileStableAndGrid(t *testing.T) {
	st := For(ChannelStable)
	if st.Channel != ChannelStable ||
		st.BinaryName != "hexokit" ||
		st.ShortAlias != "xk" ||
		st.HomeName != "hexokit" ||
		!st.UseLegacyHomeFallback ||
		st.DaemonSocket != "rk-daemon" ||
		st.DaemonSession != "rk-daemon" ||
		st.DaemonCacheDir != "rk" ||
		st.LaunchdLabel != "ai.shll.hexokit.daemon" ||
		st.LaunchdStartLabel != "ai.shll.hexokit.daemon-start" ||
		st.SystemdUnitName != "hexokit-daemon.service" ||
		st.TailnetHostnamePrefix != "hk-" ||
		st.TailnetFallbackHost != "hk-host" ||
		st.DesktopProductName != "HexoKit" ||
		st.DesktopAppBundleName != "HexoKit.app" ||
		st.DesktopBundleID != "ai.shll.run-kit" ||
		st.DesktopAssetPrefix != "hexokit-desktop-" ||
		st.DesktopLinuxEntryName != "hexokit-desktop.desktop" ||
		st.DesktopLinuxBinName != "hexokit-desktop" ||
		st.DesktopLinuxIconName != "hexokit-desktop" ||
		st.TarballPrefix != "hexokit-" ||
		st.IsPrereleaseChannel ||
		st.PrereleaseMarker != "" {
		t.Fatalf("unexpected stable profile: %+v", st)
	}
	if !slices.Equal(st.CLIInvocationAliases, []string{"xk", "rk", "run-kit"}) {
		t.Fatalf("stable CLIInvocationAliases = %v", st.CLIInvocationAliases)
	}

	gr := For(ChannelGrid)
	if gr.Channel != ChannelGrid ||
		gr.BinaryName != "hexokit-grid" ||
		gr.ShortAlias != "xk-grid" ||
		gr.HomeName != "hexokit-grid" ||
		gr.UseLegacyHomeFallback ||
		gr.DaemonSocket != "rk-grid-daemon" ||
		gr.DaemonSession != "rk-grid-daemon" ||
		gr.DaemonCacheDir != "rk-grid" ||
		gr.LaunchdLabel != "hexokit-grid.daemon" ||
		gr.LaunchdStartLabel != "hexokit-grid.daemon-start" ||
		gr.SystemdUnitName != "hexokit-grid.daemon.service" ||
		gr.TailnetHostnamePrefix != "hk-grid-" ||
		gr.TailnetFallbackHost != "hk-grid-host" ||
		gr.DesktopProductName != "HexoKit Grid" ||
		gr.DesktopAppBundleName != "HexoKit Grid.app" ||
		gr.DesktopBundleID != "ai.shll.hexokit.grid" ||
		gr.DesktopAssetPrefix != "hexokit-grid-desktop-" ||
		gr.DesktopLinuxEntryName != "hexokit-grid-desktop.desktop" ||
		gr.DesktopLinuxBinName != "hexokit-grid-desktop" ||
		gr.DesktopLinuxIconName != "hexokit-grid-desktop" ||
		gr.TarballPrefix != "hexokit-grid-" ||
		!gr.IsPrereleaseChannel ||
		gr.PrereleaseMarker != "-grid." {
		t.Fatalf("unexpected grid profile: %+v", gr)
	}
	if !slices.Equal(gr.CLIInvocationAliases, []string{"xk-grid"}) {
		t.Fatalf("grid CLIInvocationAliases = %v", gr.CLIInvocationAliases)
	}

	// Mutating returned slice must not affect subsequent calls.
	gr.CLIInvocationAliases[0] = "mutated"
	if got := For(ChannelGrid).CLIInvocationAliases[0]; got != "xk-grid" {
		t.Fatalf("CLIInvocationAliases mutated across calls: %q", got)
	}
}

func TestOverrideForTest(t *testing.T) {
	if got := Current().Channel; got != ChannelStable {
		t.Fatalf("default Current().Channel = %q, want stable", got)
	}
	restore := OverrideForTest(ChannelGrid)
	if got := Current().Channel; got != ChannelGrid {
		t.Fatalf("overridden Current().Channel = %q, want grid", got)
	}
	restore()
	if got := Current().Channel; got != ChannelStable {
		t.Fatalf("restored Current().Channel = %q, want stable", got)
	}
}

func TestMatchesPrereleaseTag(t *testing.T) {
	cases := []struct {
		tag  string
		ch   Channel
		want bool
	}{
		{"v4.1.0-grid.1", ChannelGrid, true},
		{"v4.1.0-grid.10", ChannelGrid, true},
		{"v4.1.0-grid.rc1", ChannelGrid, true},
		{"v4.1.0", ChannelGrid, false},
		{"v4.1.0-rc.1", ChannelGrid, false},
		{"4.1.0-grid.1", ChannelGrid, false},
		{"v-grid.1", ChannelGrid, false},
		{"v4.1.0-grid.", ChannelGrid, false},
		{"v4.1.0-grid.1\n", ChannelGrid, false},
		{"v4.1.0-grid.1", ChannelStable, false},
		{"v4.1.0", ChannelStable, false},
	}
	for _, tc := range cases {
		if got := MatchesPrereleaseTag(tc.tag, tc.ch); got != tc.want {
			t.Errorf("MatchesPrereleaseTag(%q, %q) = %v, want %v", tc.tag, tc.ch, got, tc.want)
		}
	}
}

func TestComparePrereleaseTags(t *testing.T) {
	tags := []string{
		"v4.1.0-grid.10",
		"v4.0.9-grid.99",
		"v4.1.0-grid.2",
		"v4.2.0-grid.1",
		"v4.1.0-grid.1",
	}
	slices.SortFunc(tags, ComparePrereleaseTags)
	want := []string{
		"v4.0.9-grid.99",
		"v4.1.0-grid.1",
		"v4.1.0-grid.2",
		"v4.1.0-grid.10",
		"v4.2.0-grid.1",
	}
	if !slices.Equal(tags, want) {
		t.Fatalf("sorted tags = %v, want %v", tags, want)
	}

	if got := ComparePrereleaseTags("v4.1.0-grid.2", "v4.1.0-grid.2"); got != 0 {
		t.Fatalf("equal tags returned %d, want 0", got)
	}
	if got := ComparePrereleaseTags("v4.1.0-grid.a", "v4.1.0-grid.b"); got >= 0 {
		t.Fatalf("non-numeric fallback returned %d, want < 0", got)
	}
}
