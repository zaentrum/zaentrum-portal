package store

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// 19.C6: a notice keeps the page it opens — the key and the values, as text
// — and answers it as it was posted, when posted and in the person's list;
// one that opens none answers none. The table keeps a key to a contribution's
// length, and the values an object, whoever writes to it.
func TestRC19C6ANoticeKeepsThePageItOpens(t *testing.T) {
	st := noticeStore(t)
	ctx := context.Background()
	page := &model.NoticeOpen{Key: "title", With: map[string]string{"kind": "series", "id": "7"}}
	posted, _, err := st.PostNotice(ctx, NewNotice{Sub: "user-mia", Addon: "sample", Title: "Ready", Body: "It is there.", ItemID: "item-1", Open: page})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(posted.Open, page) || posted.ItemID != "item-1" || posted.Link != "" {
		t.Errorf("posted %+v", posted)
	}
	post(t, st, "user-mia", "sample", "no page")
	if _, _, err := st.PostNotice(ctx, NewNotice{Sub: "user-mia", Addon: "sample", Title: "no value", Body: "b", Open: &model.NoticeOpen{Key: "about"}}); err != nil {
		t.Fatal(err)
	}
	mine, _, err := st.Notices(ctx, "user-mia", 0)
	if err != nil || titles(mine) != "no value,no page,Ready" {
		t.Fatalf("mia's = %q, %v", titles(mine), err)
	}
	if want := (&model.NoticeOpen{Key: "about", With: map[string]string{}}); !reflect.DeepEqual(mine[0].Open, want) {
		t.Errorf("a page that takes no value: %+v", mine[0].Open)
	}
	if mine[1].Open != nil {
		t.Errorf("a notice without a page: %+v", mine[1].Open)
	}
	if !reflect.DeepEqual(mine[2].Open, page) {
		t.Errorf("the page, read back: %+v", mine[2].Open)
	}

	if _, _, err := st.PostNotice(ctx, NewNotice{Sub: "user-mia", Addon: "sample", Title: "t", Body: "b", Open: &model.NoticeOpen{Key: strings.Repeat("a", 33)}}); err == nil {
		t.Error("a key of 33 characters: stored")
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO notices (sub, addon, title, body, open_key, open_with) VALUES ('user-mia', 'sample', 't', 'b', 'title', '["7"]')`); err == nil {
		t.Error("values that are no object: stored")
	}
}
