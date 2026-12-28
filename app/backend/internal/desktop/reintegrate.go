package desktop

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"hexokit/internal/buildid"
)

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

func reintegrateIconSizeDir(root, iconName string) string {
	matches, _ := filepath.Glob(filepath.Join(linuxCurrentPath(root), "usr", "share", "icons", "hicolor", "*", "apps", iconName+".png"))
	if len(matches) == 0 {
		return "1024x1024"
	}
	return filepath.Base(filepath.Dir(filepath.Dir(matches[0])))
}
