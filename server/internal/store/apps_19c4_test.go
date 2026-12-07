package store

import "testing"

// 19.C4, 19.4.5: an addon is answered to the apps only while its app is
// switched on, so the registry reads the app's switch with the addon, in one
// list and for one addon alike.
func TestRC19C4AnAddonIsReadWithItsAppsSwitch(t *testing.T) {
	st, ctx := migrated(t)
	in := switchesInstall("h1", true, findStored)
	if _, err := st.InstallAddon(ctx, in); err != nil {
		t.Fatalf("install: %v", err)
	}
	for _, enabled := range []bool{true, false, true} {
		app := in.App
		app.Enabled = enabled
		if err := st.UpsertApp(ctx, app); err != nil {
			t.Fatal(err)
		}
		one, err := st.GetAddon(ctx, "requests")
		if err != nil || one.AppEnabled != enabled {
			t.Errorf("GetAddon, the app switched %v: %v %v", enabled, one.AppEnabled, err)
		}
		all, err := st.ListAddons(ctx)
		if err != nil || len(all) != 1 || all[0].AppEnabled != enabled {
			t.Errorf("ListAddons, the app switched %v: %+v %v", enabled, all, err)
		}
	}
}
