package store

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// H.C20: an add never writes over what is there, and a change of one row
// writes over no other change of it, against Postgres.

// seeded is a migrated registry with one row of each kind, keyed mine.
func seeded(t *testing.T) (*Store, context.Context) {
	t.Helper()
	st, ctx := migrated(t)
	for _, err := range []error{
		st.InsertApp(ctx, model.App{Key: "mine", Title: "mine", Kind: "tool", Enabled: true}),
		st.InsertSpace(ctx, model.Space{Key: "mine", Title: "mine", Order: 90, Audience: []string{"ops"}}),
		st.InsertTile(ctx, model.Tile{Key: "mine", AppKey: "mine", SpaceKey: "mine", Title: "mine", Enabled: true, Audience: []string{"ops"}}),
		st.InsertExtension(ctx, model.Extension{Key: "mine", Slot: "search.empty", Kind: "link", Label: "mine", URL: "/portal/", Enabled: true}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return st, ctx
}

func TestH_C20AnInsertWritesOverNothing(t *testing.T) {
	st, ctx := seeded(t)
	for name, err := range map[string]error{
		"app":       st.InsertApp(ctx, model.App{Key: "mine", Title: "other"}),
		"space":     st.InsertSpace(ctx, model.Space{Key: "mine", Title: "other"}),
		"tile":      st.InsertTile(ctx, model.Tile{Key: "mine", AppKey: "mine", SpaceKey: "mine", Title: "other"}),
		"extension": st.InsertExtension(ctx, model.Extension{Key: "mine", Slot: "other"}),
	} {
		if !errors.Is(err, ErrExists) {
			t.Errorf("%s: %v, want ErrExists", name, err)
		}
	}
	app, _ := st.GetApp(ctx, "mine")
	sp, _ := st.GetSpace(ctx, "mine")
	tile, _ := st.GetTile(ctx, "mine")
	ext, _ := st.GetExtension(ctx, "mine")
	if app.Title != "mine" || sp.Title != "mine" || tile.Title != "mine" || ext.Slot != "search.empty" {
		t.Errorf("written over: %+v %+v %+v %+v", app, sp, tile, ext)
	}
}

func TestH_C20APatchWritesTheStoredRow(t *testing.T) {
	st, ctx := seeded(t)
	// A change that names no audience keeps the stored one.
	if err := st.PatchSpace(ctx, "mine", func(sp *model.Space) error { sp.Order = 91; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := st.PatchTile(ctx, "mine", func(tl *model.Tile) error { tl.Order = 3; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := st.PatchApp(ctx, "mine", func(a *model.App) error { a.Description = "d"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := st.PatchExtension(ctx, "mine", func(e *model.Extension) error { e.Order = 5; return nil }); err != nil {
		t.Fatal(err)
	}
	sp, _ := st.GetSpace(ctx, "mine")
	tile, _ := st.GetTile(ctx, "mine")
	app, _ := st.GetApp(ctx, "mine")
	ext, _ := st.GetExtension(ctx, "mine")
	if sp.Order != 91 || sp.Title != "mine" || !slices.Equal(sp.Audience, []string{"ops"}) {
		t.Errorf("space %+v", sp)
	}
	if tile.Order != 3 || tile.Title != "mine" || !tile.Enabled || !slices.Equal(tile.Audience, []string{"ops"}) {
		t.Errorf("tile %+v", tile)
	}
	if app.Description != "d" || app.Title != "mine" || !app.Enabled {
		t.Errorf("app %+v", app)
	}
	if ext.Order != 5 || ext.Label != "mine" || !ext.Enabled {
		t.Errorf("extension %+v", ext)
	}

	// A change that is refused writes nothing; a key that isn't there is
	// none, and is not made.
	no := errors.New("no")
	if err := st.PatchTile(ctx, "mine", func(tl *model.Tile) error { tl.Title = "other"; return no }); !errors.Is(err, no) {
		t.Errorf("refused: %v", err)
	}
	if tile, _ := st.GetTile(ctx, "mine"); tile.Title != "mine" {
		t.Errorf("a refused change wrote %+v", tile)
	}
	for name, err := range map[string]error{
		"app":       st.PatchApp(ctx, "none", func(*model.App) error { return nil }),
		"space":     st.PatchSpace(ctx, "none", func(*model.Space) error { return nil }),
		"tile":      st.PatchTile(ctx, "none", func(*model.Tile) error { return nil }),
		"extension": st.PatchExtension(ctx, "none", func(*model.Extension) error { return nil }),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	if _, err := st.GetApp(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a change made a row: %v", err)
	}
}

// Changes of one row at once take turns: each one's is kept.
func TestH_C20PatchesOfOneRowTakeTurns(t *testing.T) {
	st, ctx := seeded(t)
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.PatchTile(ctx, "mine", func(tl *model.Tile) error { tl.Order++; return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if tile, _ := st.GetTile(ctx, "mine"); tile.Order != n {
		t.Errorf("order = %d after %d changes of one more each", tile.Order, n)
	}
}
