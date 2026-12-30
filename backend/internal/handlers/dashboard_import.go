package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/uptrace/bun"

	"github.com/bookmarks-dashboard/backend/internal/auth"
	"github.com/bookmarks-dashboard/backend/internal/models"
)

var errImportForbidden = errors.New("you can only replace your own dashboards")

type importTarget struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	GroupCount int    `json:"groupCount"`
	ItemCount  int    `json:"itemCount"`
}

type importPreview struct {
	Name           string         `json:"name"`
	GroupCount     int            `json:"groupCount"`
	ItemCount      int            `json:"itemCount"`
	Targets        []importTarget `json:"targets"`
	MatchID        string         `json:"matchId"`
	MatchBy        string         `json:"matchBy"`
	SkipCopyHotkey bool           `json:"skipCopyHotkey"`
}

func decodeImport(r *http.Request, payload *exportPayload) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(payload); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("expected a single dashboard export")
	}
	return nil
}

func (p exportPayload) validateImport() error {
	if p.Version < 1 || p.Version > ExportFormatVersion {
		return fmt.Errorf("unsupported export version %d (supported: 1–%d)", p.Version, ExportFormatVersion)
	}
	if strings.TrimSpace(p.Dashboard.Name) == "" || p.Dashboard.Groups == nil {
		return errors.New("dashboard name and groups are required")
	}
	for _, g := range p.Dashboard.Groups {
		if g.Items == nil {
			return errors.New("each group must include an items array")
		}
		for _, it := range g.Items {
			if err := ValidateItemURL(it.URL); err != nil {
				return err
			}
		}
	}
	return nil
}

// An ID from another owner is only eligible for a new copy.
func foreignImportSource(ctx context.Context, db bun.IDB, ownerID, sourceID string) (bool, error) {
	if sourceID == "" {
		return false, nil
	}
	return db.NewSelect().Model((*models.Dashboard)(nil)).Where("id = ? AND owner_id <> ?", sourceID, ownerID).Exists(ctx)
}

func (h *DashboardHandler) PreviewImport(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var payload exportPayload
	if err := decodeImport(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := payload.validateImport(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	src := payload.Dashboard
	preview := importPreview{Name: src.Name, GroupCount: len(src.Groups), Targets: []importTarget{}}
	for _, g := range src.Groups {
		preview.ItemCount += len(g.Items)
	}
	foreign, err := foreignImportSource(ctx, h.db, user.ID, src.ID)
	if err == nil && !foreign {
		err = h.db.NewSelect().TableExpr("dashboards AS d").
			ColumnExpr("d.id, d.name, d.slug, COUNT(DISTINCT g.id) AS group_count, COUNT(i.id) AS item_count").
			Join("LEFT JOIN groups AS g ON g.dashboard_id = d.id").
			Join("LEFT JOIN items AS i ON i.group_id = g.id").
			Where("d.owner_id = ?", user.ID).GroupExpr("d.id").OrderExpr("d.name, d.slug").Scan(ctx, &preview.Targets)
	}
	if err == nil {
		preview.SkipCopyHotkey, err = dashboardHotkeyConflicts(ctx, h.db, user.ID, src.Hotkey, "")
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not preview import")
		return
	}
	for _, d := range preview.Targets {
		if src.ID == d.ID {
			preview.MatchID, preview.MatchBy = d.ID, "id"
			break
		}
		if src.ID == "" && d.Slug == strings.ToLower(strings.TrimSpace(src.Slug)) {
			preview.MatchID, preview.MatchBy = d.ID, "slug"
			break
		}
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *DashboardHandler) Import(w http.ResponseWriter, r *http.Request) {
	h.runImport(w, r, "")
}

func (h *DashboardHandler) ReplaceImport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing dashboard id")
		return
	}
	h.runImport(w, r, id)
}

func (h *DashboardHandler) runImport(w http.ResponseWriter, r *http.Request, targetID string) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var payload exportPayload
	if err := decodeImport(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	d, err := h.importPayload(r.Context(), user, payload, targetID, "")
	if err != nil {
		switch {
		case errors.Is(err, errImportForbidden):
			writeError(w, http.StatusForbidden, err.Error())
		case errors.Is(err, errHotkeyConflict):
			writeError(w, http.StatusConflict, err.Error())
		default:
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	status := http.StatusCreated
	if targetID != "" {
		status = http.StatusOK
	}
	writeJSON(w, status, d)
}

func (h *DashboardHandler) importPayload(ctx context.Context, user *models.User, payload exportPayload, targetID, namePrefix string) (*models.Dashboard, error) {
	if err := payload.validateImport(); err != nil {
		return nil, err
	}
	src := payload.Dashboard
	src.Hotkey = normalizeHotkey(src.Hotkey)
	layout := src.Layout
	if layout == "" {
		layout = models.LayoutRows
	}
	width := src.Width
	if width == "" {
		width = models.WidthDefault
	}
	privacy := src.Privacy
	if privacy == "" {
		privacy = models.PrivacyPrivate
	}
	d := &models.Dashboard{
		ID: targetID, OwnerID: user.ID, Name: namePrefix + src.Name,
		Description: src.Description, Icon: src.Icon, IconDark: src.IconDark,
		Layout: layout, Width: width, Privacy: privacy, CleanMode: src.CleanMode,
		Hotkey: src.Hotkey, HotkeyLabel: src.HotkeyLabel,
	}
	d.OpenInNewTab = src.OpenInNewTab == nil || *src.OpenInNewTab

	err := h.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if targetID != "" {
			foreign, err := foreignImportSource(ctx, tx, user.ID, src.ID)
			if err != nil {
				return err
			}
			if foreign {
				return errImportForbidden
			}
			owned, err := tx.NewSelect().Model((*models.Dashboard)(nil)).Where("id = ? AND owner_id = ?", targetID, user.ID).Exists(ctx)
			if err != nil {
				return err
			}
			if !owned {
				return errImportForbidden
			}
			// Remove the old shortcuts before checking the incoming set.
			if _, err := tx.NewDelete().Model((*models.Group)(nil)).Where("dashboard_id = ?", targetID).Exec(ctx); err != nil {
				return err
			}
		}
		conflict, err := dashboardHotkeyConflicts(ctx, tx, user.ID, d.Hotkey, d.ID)
		if err != nil {
			return err
		}
		if conflict {
			return hotkeyConflictError(d.Hotkey, d.HotkeyLabel)
		}
		if targetID != "" {
			// Only update portable settings. Keep the target URL, access and default flags.
			res, err := tx.NewUpdate().Model(d).Column("name", "description", "icon", "icon_dark", "layout", "width", "clean_mode", "open_in_new_tab", "hotkey", "hotkey_label").
				Where("id = ? AND owner_id = ?", targetID, user.ID).Exec(ctx)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return errImportForbidden
			}
		} else {
			d.ID = uuid.NewString()
			base := src.Slug
			if base == "" {
				base = strings.ReplaceAll(d.Name, " ", "-")
			}
			d.Slug = uniqueSlug(ctx, tx, base)
			if _, err := tx.NewInsert().Model(d).Value("open_in_new_tab", "?", d.OpenInNewTab).Exec(ctx); err != nil {
				return err
			}
		}
		if err := insertImportGroups(ctx, tx, user.ID, d.ID, src.Groups); err != nil {
			return err
		}
		return fullDashboardQuery(tx, d).Where("id = ?", d.ID).Scan(ctx)
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

func insertImportGroups(ctx context.Context, tx bun.Tx, ownerID, dashboardID string, groups []exportGroup) error {
	for gi, gs := range groups {
		g := &models.Group{
			ID: uuid.NewString(), DashboardID: dashboardID,
			Title: gs.Title, Description: gs.Description, Icon: gs.Icon, IconDark: gs.IconDark,
			ItemSize: gs.ItemSize, Position: gs.Position, OpenInNewTab: gs.OpenInNewTab,
		}
		if g.ItemSize == "" {
			g.ItemSize = models.Size1x1
		}
		if g.Position == 0 && gi > 0 {
			g.Position = gi
		}
		if _, err := tx.NewInsert().Model(g).Exec(ctx); err != nil {
			return err
		}
		for ii, is := range gs.Items {
			is.Hotkey = normalizeHotkey(is.Hotkey)
			conflict, err := itemHotkeyConflicts(ctx, tx, ownerID, is.Hotkey)
			if err != nil {
				return err
			}
			if conflict {
				return hotkeyConflictError(is.Hotkey, is.HotkeyLabel)
			}
			it := &models.Item{
				ID: uuid.NewString(), GroupID: g.ID,
				Title: is.Title, Description: is.Description, URL: is.URL,
				Icon: is.Icon, IconDark: is.IconDark, PingEnabled: is.PingEnabled,
				PingOnlyDown: is.PingOnlyDown, PingURL: is.PingURL, PingSkipTLS: is.PingSkipTLS,
				Hotkey: is.Hotkey, HotkeyLabel: is.HotkeyLabel, Position: is.Position, OpenInNewTab: is.OpenInNewTab,
			}
			if it.Icon == "" {
				it.Icon = "mdi:link"
			}
			if it.Position == 0 && ii > 0 {
				it.Position = ii
			}
			if _, err := tx.NewInsert().Model(it).Exec(ctx); err != nil {
				return err
			}
		}
	}

	return nil
}
