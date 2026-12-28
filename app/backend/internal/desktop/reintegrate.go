package desktop

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"hexokit/internal/buildid"
)

// ReintegrateLinux rewrites the user-scope Linux desktop integration — the
// .desktop launcher entry, the hicolor icon, and the ~/.local/bin symlink —
// against an already-installed root, so the absolute Exec= and link target
// follow the root after it moves (the ~/.rk → state-home move). No download or
// release state is involved, so the Installer is built with the active channel
// profile and only Run, UserHome and Progress are read by the integration.
// Same posture as the install-time integration: every failure is a Progress
// warning, never an error.
func ReintegrateLinux(ctx context.Context, root string, progress io.Writer) {
	if progress == nil {
		progress = io.Discard
	}
	p := buildid.Current()
	ins := &Installer{
		Run:                   runCommand,
		UserHome:              os.UserHomeDir,
		Progress:              progress,
		Channel:               p.Channel,
		ProductName:           p.DesktopProductName,
		AppBundleName:         p.DesktopAppBundleName,
		BundleID:              p.DesktopBundleID,
		AssetPrefix:           p.DesktopAssetPrefix,
		LinuxDesktopEntryName: p.DesktopLinuxEntryName,
		LinuxBinName:          p.DesktopLinuxBinName,
		LinuxIconName:         p.DesktopLinuxIconName,
	}
	ins.integrateLinux(ctx, root, reintegrateIconSizeDir(root, ins.linuxIconName()))
}

// reintegrateIconSizeDir rediscovers the hicolor size directory shipped in
// the installed tree. The fallback is the size the AppImage is known to
// carry; a missing icon then surfaces as integrateLinux's usual warning.
func reintegrateIconSizeDir(root, iconName string) string {
	matches, _ := filepath.Glob(filepath.Join(linuxCurrentPath(root), "usr", "share", "icons", "hicolor", "*", "apps", iconName+".png"))
	if len(matches) == 0 {
		return "1024x1024"
	}
	return filepath.Base(filepath.Dir(filepath.Dir(matches[0])))
}
