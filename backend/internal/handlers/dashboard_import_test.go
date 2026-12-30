package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/bookmarks-dashboard/backend/internal/auth"
	"github.com/bookmarks-dashboard/backend/internal/config"
	appdb "github.com/bookmarks-dashboard/backend/internal/db"
	"github.com/bookmarks-dashboard/backend/internal/models"
)

func TestDashboardImport(t *testing.T) {
	db, err := appdb.Connect(&config.Config{DatabasePath: filepath.Join(t.TempDir(), "import.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	owner := &models.User{ID: "owner", Username: "owner", Role: models.RoleAdmin}
	ctx := context.WithValue(context.Background(), auth.UserContextKey, owner)
	for _, m := range []any{
		owner, &models.User{ID: "other", Username: "other"},
		&models.Dashboard{ID: "one", OwnerID: owner.ID, Slug: "original", Name: "Original", IsMain: true, IsDefault: true, Privacy: models.PrivacyPublic, Hotkey: "Ctrl+KeyA"},
		&models.Dashboard{ID: "two", OwnerID: owner.ID, Slug: "second", Name: "Second", Hotkey: "Ctrl+KeyB"},
		&models.Dashboard{ID: "foreign", OwnerID: "other", Slug: "foreign", Name: "Foreign"},
		&models.Group{ID: "g", DashboardID: "one", Title: "Original group"},
		&models.Item{ID: "i", GroupID: "g", Title: "Old", URL: "https://example.org", Icon: "mdi:link", Hotkey: "Ctrl+KeyC"},
	} {
		if _, err := db.NewInsert().Model(m).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h := NewDashboardHandler(db)
	r := chi.NewRouter()
	r.Get("/{id}/export", h.Export)
	r.Post("/import/preview", h.PreviewImport)
	r.Put("/{id}/import", h.ReplaceImport)
	r.Post("/import", h.Import)
	r.Post("/{id}/clone", h.Clone)
	request := func(method, path string, payload any, status int, out any) {
		t.Helper()
		buf, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(buf)).WithContext(ctx))
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var original exportPayload
	request("GET", "/one/export", nil, 200, &original)
	if original.Version != 4 || original.Dashboard.ID != "one" {
		t.Fatal("missing export ID or version")
	}
	preview := func(p exportPayload) importPreview {
		t.Helper()
		var result importPreview
		request("POST", "/import/preview", p, 200, &result)
		return result
	}
	t.Run("match ID before slug and count only owned dashboards", func(t *testing.T) {
		p := original
		p.Dashboard.Slug = "second"
		v := preview(p)
		if v.MatchID != "one" || v.MatchBy != "id" || len(v.Targets) != 2 || v.Targets[0].GroupCount != 1 || v.Targets[0].ItemCount != 1 || v.Targets[1].GroupCount != 0 || !v.SkipCopyHotkey {
			t.Fatalf("%+v", v)
		}
		p.Dashboard.ID = "unknown"
		if v := preview(p); v.MatchID != "" || len(v.Targets) != 2 {
			t.Fatalf("%+v", v)
		}
	})
	t.Run("legacy slug match", func(t *testing.T) {
		for version := 1; version <= 3; version++ {
			p := original
			p.Version = version
			p.Dashboard.ID = ""
			if v := preview(p); v.MatchID != "one" || v.MatchBy != "slug" {
				t.Fatalf("v%d: %+v", version, v)
			}
		}
	})
	t.Run("owner checks even for admin", func(t *testing.T) {
		request("PUT", "/foreign/import", original, 403, nil)
		p := original
		p.Dashboard.ID = "foreign"
		if v := preview(p); len(v.Targets) != 0 || v.MatchID != "" {
			t.Fatal(v)
		}
		request("PUT", "/one/import", p, 403, nil)
		p.Dashboard.Hotkey = ""
		var copy models.Dashboard
		request("POST", "/import", p, 201, &copy)
		if copy.ID == "foreign" || copy.OwnerID != owner.ID {
			t.Fatal(copy)
		}
	})
	t.Run("reject incomplete file", func(t *testing.T) {
		p := original
		p.Dashboard.Groups = nil
		request("PUT", "/one/import", p, 400, nil)
		p.Dashboard.Groups = []exportGroup{{Title: "Incomplete"}}
		request("PUT", "/one/import", p, 400, nil)
		p.Dashboard.Groups = []exportGroup{{Items: []exportItem{{URL: "javascript:alert(1)"}}}}
		request("PUT", "/one/import", p, 400, nil)
	})
	t.Run("rollback after partial write", func(t *testing.T) {
		p := original
		p.Dashboard.Name = "Failed"
		p.Dashboard.Groups = []exportGroup{{Title: "New", Items: []exportItem{{Title: "First", URL: "https://example.org"}, {Title: "Conflict", URL: "https://example.org", Hotkey: "Ctrl+KeyB"}}}}
		request("PUT", "/one/import", p, 409, nil)
		p.Dashboard.Hotkey = "Ctrl+KeyB"
		request("PUT", "/one/import", p, 409, nil)
		d, err := h.loadFull(ctx, "one")
		if err != nil || d.Name != "Original" || len(d.Groups) != 1 || d.Groups[0].ID != "g" || len(d.Groups[0].Items) != 1 || d.Groups[0].Items[0].ID != "i" {
			t.Fatalf("rollback: %+v %v", d, err)
		}
	})
	t.Run("preserve identity and replace contents", func(t *testing.T) {
		p := original
		p.Dashboard.Slug = "second"
		p.Dashboard.Privacy = models.PrivacyPrivate
		p.Dashboard.Name = "New"
		off := false
		p.Dashboard.OpenInNewTab = &off
		p.Dashboard.Groups = []exportGroup{{Title: "New group", Items: []exportItem{{Title: "New", URL: "https://example.org"}}}}
		for range 2 {
			var d models.Dashboard
			request("PUT", "/one/import", p, 200, &d)
			if d.Name != "New" || d.ID != "one" || d.OwnerID != owner.ID || d.Slug != "original" || d.Privacy != models.PrivacyPublic || !d.IsMain || !d.IsDefault || d.OpenInNewTab || d.Hotkey != "Ctrl+KeyA" || len(d.Groups) != 1 || len(d.Groups[0].Items) != 1 || d.Groups[0].Items[0].Title != "New" {
				t.Fatalf("%+v", d)
			}
		}
		if n, err := db.NewSelect().Model((*models.Item)(nil)).Where("id = ?", "i").Count(ctx); err != nil || n != 0 {
			t.Fatalf("old item remains: %d %v", n, err)
		}
	})
	t.Run("copy and clone never overwrite", func(t *testing.T) {
		p := original
		p.Dashboard.Hotkey = ""
		for _, path := range []string{"/import", "/one/clone"} {
			var d models.Dashboard
			request("POST", path, p, 201, &d)
			if d.ID == "one" || d.Slug == "original" || d.IsDefault || d.IsMain || d.Hotkey != "" {
				t.Fatal(d)
			}
		}
	})
	t.Run("manual replacement with old export", func(t *testing.T) {
		p := original
		p.Version = 1
		p.Dashboard.ID = ""
		p.Dashboard.Hotkey = ""
		p.Dashboard.Groups = []exportGroup{}
		var d models.Dashboard
		request("PUT", "/two/import", p, 200, &d)
		if d.ID != "two" || d.Slug != "second" || d.Name != "Original" || len(d.Groups) != 0 {
			t.Fatal(d)
		}
	})
}
