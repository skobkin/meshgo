//go:build !linux

package platform

type unsupportedLauncherManager struct{}

func newLauncherManager() LauncherManager {
	return unsupportedLauncherManager{}
}

func (unsupportedLauncherManager) Sync(LauncherRequest) (LauncherResult, error) {
	return LauncherResult{Skipped: LauncherSkipNotSupported}, nil
}
