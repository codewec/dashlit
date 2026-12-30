package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/bookmarks-dashboard/backend/internal/auth"
	"github.com/bookmarks-dashboard/backend/internal/config"
	appdb "github.com/bookmarks-dashboard/backend/internal/db"
	"github.com/bookmarks-dashboard/backend/internal/models"
)

func TestCloneItemToGroup(t *testing.T) {
	db, err := appdb.Connect(&config.Config{DatabasePath: filepath.Join(t.TempDir(), "copy.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	owner := &models.User{ID: "owner", Username: "owner", Role: models.RoleUser}
	other := &models.User{ID: "other", Username: "other", Role: models.RoleUser}
	ctx := context.Background()
	newTab := false
	source := &models.Item{ID: "item", GroupID: "g1", Title: "Mail", URL: "https://example.org", Description: "Inbox", Icon: "mdi:mail", IconDark: "mdi:mail-outline", PingEnabled: true, PingOnlyDown: true, PingSkipTLS: true, PingURL: "https://example.org/status", Hotkey: "Alt+KeyA", HotkeyLabel: "A", OpenInNewTab: &newTab, Position: 2}
	for _, m := range []any{
		owner, other,
		&models.Dashboard{ID: "src", Slug: "src", Name: "Source", OwnerID: owner.ID},
		&models.Dashboard{ID: "dst", Slug: "dst", Name: "Destination", OwnerID: owner.ID},
		&models.Dashboard{ID: "private", Slug: "private", Name: "Private", OwnerID: other.ID, Hotkey: source.Hotkey},
		&models.Group{ID: "g1", Title: "Source", DashboardID: "src"},
		&models.Group{ID: "g2", Title: "Target", DashboardID: "dst"},
		&models.Group{ID: "g3", Title: "Private", DashboardID: "private"},
		source,
		&models.Item{ID: "existing", GroupID: "g2", Title: "Existing", URL: "https://example.org", Icon: "mdi:link", Position: 7},
	} {
		if _, err := db.NewInsert().Model(m).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h := NewGroupItemHandler(db)
	r := chi.NewRouter()
	r.Post("/items/{id}/clone-to", h.CloneItemToGroup)
	r.Post("/items/{id}/clone", h.CloneItem)
	admin := *owner
	admin.Role = models.RoleAdmin
	for _, tc := range []struct {
		name             string
		user             *models.User
		dashboard, group string
		status           int
	}{
		{"no source access", other, "private", "g3", 403},
		{"no destination access", owner, "private", "g3", 403},
		{"conflicting dashboard shortcut", &admin, "private", "g3", 409},
		{"wrong dashboard", owner, "dst", "g3", 404},
		{"missing group", owner, "dst", "missing", 404},
		{"empty group id", owner, "dst", "", 400},
		{"same dashboard", owner, "src", "g1", 400},
		{"copy to another dashboard", owner, "dst", "g2", 201},
		{"local clone", owner, "", "", 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/items/item/clone-to"
			if tc.dashboard == "" {
				path = "/items/item/clone"
			}
			body, _ := json.Marshal(map[string]string{"dashboardId": tc.dashboard, "groupId": tc.group})
			req := httptest.NewRequest("POST", path, bytes.NewReader(body)).WithContext(context.WithValue(ctx, auth.UserContextKey, tc.user))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if w.Code != 201 {
				return
			}
			var created models.Item
			if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
				t.Fatal(err)
			}
			if created.ID == "" || created.ID == source.ID {
				t.Fatal("expected new id")
			}
			want := *source
			want.ID = created.ID
			if tc.dashboard == "" {
				want.Position++
				want.Title += " (copy)"
			} else {
				want.GroupID = tc.group
				want.Position = 8
			}
			var saved models.Item
			if err := db.NewSelect().Model(&saved).Where("id = ?", created.ID).Scan(ctx); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved, want) {
				t.Fatalf("got %+v, want %+v", saved, want)
			}
		})
	}
	var original models.Item
	if err := db.NewSelect().Model(&original).Where("id = ?", source.ID).Scan(ctx); err != nil || !reflect.DeepEqual(&original, source) {
		t.Fatalf("original changed: %+v %v", original, err)
	}
	if count, err := db.NewSelect().Model((*models.Item)(nil)).Count(ctx); err != nil || count != 4 {
		t.Fatalf("items: %d %v", count, err)
	}
}
