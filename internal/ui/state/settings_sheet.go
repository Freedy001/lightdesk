package state

const (
	SettingsTabLocal = iota
	SettingsTabRemote
	SettingsTabCull
	SettingsTabSync
	SettingsTabEnv
)

// SettingsSheetState holds the visibility and active tab of the settings dialog.
type SettingsSheetState struct {
	Open bool
	Tab  int
}

// OpenSettings opens the settings sheet on its current tab.
func (a *Browser) OpenSettings() {
	a.Settings.Open = true
	if a.Settings.Tab == SettingsTabSync {
		a.RefreshSyncDevices()
	}
	a.RefreshSearchAssetStatus()
	a.refreshSearchCacheInfo()
}

// DismissSettings flushes any in-progress text field edits when the settings sheet closes.
func (a *Browser) DismissSettings() {
	a.PersistSearchPreferences()
	if a.Search.remoteDirty {
		a.ApplyRemoteSettings()
	}
}

// OpenSyncSettings opens the unified Settings sheet directly on the 云盘同步 tab.
func (a *Browser) OpenSyncSettings() {
	a.Search.IndexPopoverOpen = false
	a.Sync.ConflictDialogOpen = false
	a.Settings.Tab = SettingsTabSync
	a.Settings.Open = true
	a.RefreshSyncDevices()
	if a.Sync.provider != nil && a.Sync.provider.IsAuthenticated() && len(a.Sync.RemoteFolders) == 0 && !a.Sync.LoadingFolders {
		a.RefreshSyncAccountAndFolders()
	}
}
