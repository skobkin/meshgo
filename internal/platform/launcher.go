package platform

// LauncherSkipReason says why the menu entry was left alone.
type LauncherSkipReason string // "" means not skipped

const (
	LauncherSkipNotSupported         LauncherSkipReason = "not supported on this system"
	LauncherSkipNotRelease           LauncherSkipReason = "not a release version"
	LauncherSkipManagedBuild         LauncherSkipReason = "built for a package manager"
	LauncherSkipRoot                 LauncherSkipReason = "running as root"
	LauncherSkipFlatpak              LauncherSkipReason = "running in Flatpak"
	LauncherSkipSnap                 LauncherSkipReason = "running as a Snap"
	LauncherSkipAppImage             LauncherSkipReason = "running as an AppImage"
	LauncherSkipExecutableMissing    LauncherSkipReason = "executable not found"
	LauncherSkipNotExecutable        LauncherSkipReason = "not a regular executable file"
	LauncherSkipExecutableOwner      LauncherSkipReason = "executable belongs to another user"
	LauncherSkipHomeUnknown          LauncherSkipReason = "home directory unknown"
	LauncherSkipHomeOwner            LauncherSkipReason = "home directory belongs to another user"
	LauncherSkipUpdateBackup         LauncherSkipReason = "executable is an update backup"
	LauncherSkipOutsideHome          LauncherSkipReason = "executable is outside the home directory"
	LauncherSkipTemporaryLocation    LauncherSkipReason = "executable is in a download, cache, temporary or build folder"
	LauncherSkipLocation             LauncherSkipReason = "executable is not in a manual installation folder"
	LauncherSkipUnsupportedPath      LauncherSkipReason = "executable path cannot be written to a desktop entry"
	LauncherSkipDataOutsideHome      LauncherSkipReason = "data directory is outside the home directory"
	LauncherSkipDataUncertain        LauncherSkipReason = "data directory cannot be checked"
	LauncherSkipSystemEntry          LauncherSkipReason = "a system menu entry exists"
	LauncherSkipSystemEntryUncertain LauncherSkipReason = "system menu entries cannot be checked"
	LauncherSkipForeignEntry         LauncherSkipReason = "menu entry was not created by MeshGo"
	LauncherSkipEditedEntry          LauncherSkipReason = "menu entry was edited"
	LauncherSkipForeignIcon          LauncherSkipReason = "menu icon was edited or not created by MeshGo"
	LauncherSkipOtherCopy            LauncherSkipReason = "menu entry belongs to another copy"
	LauncherSkipOtherCopyUnknown     LauncherSkipReason = "the copy in the menu entry cannot be checked"
	LauncherSkipTargetChanged        LauncherSkipReason = "a file changed while being written"
)

// LauncherRequest describes the running build and the icon to install.
type LauncherRequest struct {
	Executable string // from ResolveExecutablePath; symlinks may be unresolved
	Release    bool   // the version is a release
	Managed    bool   // built for a package manager
	Icon       []byte // SVG to install
	// KnownIcons are all built-in launcher SVGs, including Icon. An installed
	// icon which equals one of them may be replaced even if the entry does not
	// record it. When a shipped launcher.svg is redrawn, its old bytes have to
	// stay listed: the entry may have been deleted before the update, or a write
	// of the pair interrupted and a newer release started next.
	KnownIcons [][]byte
}

// LauncherResult reports what Sync did.
type LauncherResult struct {
	Skipped      LauncherSkipReason
	IconWritten  bool
	EntryWritten bool
}

// LauncherManager keeps the application menu entry of a manual installation.
type LauncherManager interface {
	Sync(req LauncherRequest) (LauncherResult, error)
}

func NewLauncherManager() LauncherManager {
	return newLauncherManager()
}
