package handlers

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/uptrace/bun"

	"github.com/bookmarks-dashboard/backend/internal/auth"
	"github.com/bookmarks-dashboard/backend/internal/models"
)

type GroupItemHandler struct {
	db                 *bun.DB
	httpClient         *http.Client
	insecureHTTPClient *http.Client
}

func NewGroupItemHandler(db *bun.DB) *GroupItemHandler {
	insecureTransport := http.DefaultTransport.(*http.Transport).Clone()
	insecureTransport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec -- explicit per-item opt-in
	// A 3xx already counts as "up"; following it would let a pinged URL steer
	// the server to arbitrary hosts.
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &GroupItemHandler{
		db: db,
		httpClient: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: noRedirect,
		},
		insecureHTTPClient: &http.Client{
			Timeout:       5 * time.Second,
			Transport:     insecureTransport,
			CheckRedirect: noRedirect,
		},
	}
}

func (h *GroupItemHandler) canEditDashboard(r *http.Request, dashboardID string) (*models.Dashboard, bool) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		return nil, false
	}
	d := new(models.Dashboard)
	if err := h.db.NewSelect().Model(d).Where("id = ?", dashboardID).Scan(r.Context()); err != nil {
		return nil, false
	}
	if d.OwnerID != user.ID && user.Role != models.RoleAdmin {
		return nil, false
	}
	return d, true
}

type createGroupReq struct {
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	Icon         string          `json:"icon"`
	IconDark     string          `json:"iconDark"`
	ItemSize     models.ItemSize `json:"itemSize"`
	Position     int             `json:"position"`
	OpenInNewTab *bool           `json:"openInNewTab"`
}

func (h *GroupItemHandler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	dashboardID := chi.URLParam(r, "dashboardID")
	if _, ok := h.canEditDashboard(r, dashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var req createGroupReq
	if err := decodeJSON(r, &req); err != nil || req.Title == "" {
		writeError(w, http.StatusBadRequest, "title required")
		return
	}
	if req.ItemSize == "" {
		req.ItemSize = models.Size1x1
	}
	g := &models.Group{
		ID:           uuid.NewString(),
		DashboardID:  dashboardID,
		Title:        req.Title,
		Description:  req.Description,
		Icon:         req.Icon,
		IconDark:     req.IconDark,
		ItemSize:     req.ItemSize,
		Position:     req.Position,
		OpenInNewTab: req.OpenInNewTab,
	}
	if _, err := h.db.NewInsert().Model(g).Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (h *GroupItemHandler) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", id).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, ok := h.canEditDashboard(r, g.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		Title       *string          `json:"title"`
		Description *string          `json:"description"`
		Icon        *string          `json:"icon"`
		IconDark    *string          `json:"iconDark"`
		ItemSize    *models.ItemSize `json:"itemSize"`
		Position    *int             `json:"position"`
		// RawMessage distinguishes an omitted field from an explicit null (inherit).
		OpenInNewTab json.RawMessage `json:"openInNewTab"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if req.Title != nil {
		g.Title = *req.Title
	}
	if req.Description != nil {
		g.Description = *req.Description
	}
	if req.Icon != nil {
		g.Icon = *req.Icon
	}
	if req.IconDark != nil {
		g.IconDark = *req.IconDark
	}
	if req.ItemSize != nil {
		g.ItemSize = *req.ItemSize
	}
	if req.Position != nil {
		g.Position = *req.Position
	}
	if req.OpenInNewTab != nil {
		if string(req.OpenInNewTab) == "null" {
			g.OpenInNewTab = nil
		} else if err := json.Unmarshal(req.OpenInNewTab, &g.OpenInNewTab); err != nil {
			writeError(w, http.StatusBadRequest, "openInNewTab must be boolean or null")
			return
		}
	}
	if _, err := h.db.NewUpdate().Model(g).WherePK().Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (h *GroupItemHandler) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", id).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, ok := h.canEditDashboard(r, g.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	if _, err := h.db.NewDelete().Model(g).WherePK().Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type createItemReq struct {
	Title        string `json:"title"`
	Description  string `json:"description"`
	URL          string `json:"url"`
	Icon         string `json:"icon"`
	IconDark     string `json:"iconDark"`
	PingEnabled  bool   `json:"pingEnabled"`
	PingOnlyDown bool   `json:"pingOnlyDown"`
	PingURL      string `json:"pingUrl"`
	PingSkipTLS  bool   `json:"pingSkipTls"`
	Hotkey       string `json:"hotkey"`
	HotkeyLabel  string `json:"hotkeyLabel"`
	Position     int    `json:"position"`
	OpenInNewTab *bool  `json:"openInNewTab"`
}

func (h *GroupItemHandler) CreateItem(w http.ResponseWriter, r *http.Request) {
	groupID := chi.URLParam(r, "groupID")
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", groupID).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	dashboard, ok := h.canEditDashboard(r, g.DashboardID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var req createItemReq
	if err := decodeJSON(r, &req); err != nil || req.Title == "" || req.URL == "" {
		writeError(w, http.StatusBadRequest, "title and url required")
		return
	}
	if err := ValidateItemURL(req.URL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Icon == "" {
		req.Icon = "mdi:link"
	}
	req.Hotkey = normalizeHotkey(req.Hotkey)
	conflict, err := itemHotkeyConflicts(r.Context(), h.db, dashboard.OwnerID, req.Hotkey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if conflict {
		writeError(w, http.StatusConflict, hotkeyConflictError(req.Hotkey, req.HotkeyLabel).Error())
		return
	}
	item := &models.Item{
		ID:           uuid.NewString(),
		GroupID:      groupID,
		Title:        req.Title,
		Description:  req.Description,
		URL:          req.URL,
		Icon:         req.Icon,
		IconDark:     req.IconDark,
		PingEnabled:  req.PingEnabled,
		PingOnlyDown: req.PingOnlyDown,
		PingURL:      strings.TrimSpace(req.PingURL),
		PingSkipTLS:  req.PingSkipTLS,
		Hotkey:       req.Hotkey,
		HotkeyLabel:  req.HotkeyLabel,
		Position:     req.Position,
		OpenInNewTab: req.OpenInNewTab,
	}
	if _, err := h.db.NewInsert().Model(item).Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (h *GroupItemHandler) UpdateItem(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	item := new(models.Item)
	if err := h.db.NewSelect().Model(item).Where("id = ?", id).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", item.GroupID).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	dashboard, ok := h.canEditDashboard(r, g.DashboardID)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		Title        *string `json:"title"`
		Description  *string `json:"description"`
		URL          *string `json:"url"`
		Icon         *string `json:"icon"`
		IconDark     *string `json:"iconDark"`
		PingEnabled  *bool   `json:"pingEnabled"`
		PingOnlyDown *bool   `json:"pingOnlyDown"`
		PingURL      *string `json:"pingUrl"`
		PingSkipTLS  *bool   `json:"pingSkipTls"`
		Hotkey       *string `json:"hotkey"`
		HotkeyLabel  *string `json:"hotkeyLabel"`
		Position     *int    `json:"position"`
		GroupID      *string `json:"groupId"`
		// RawMessage distinguishes an omitted field from an explicit null (inherit).
		OpenInNewTab json.RawMessage `json:"openInNewTab"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	targetDashboard := dashboard
	if req.GroupID != nil && *req.GroupID != item.GroupID {
		targetGroup := new(models.Group)
		if err := h.db.NewSelect().Model(targetGroup).Where("id = ?", *req.GroupID).Scan(r.Context()); err != nil {
			writeError(w, http.StatusNotFound, "target group not found")
			return
		}
		var ok bool
		targetDashboard, ok = h.canEditDashboard(r, targetGroup.DashboardID)
		if !ok {
			writeError(w, http.StatusForbidden, "cannot edit target dashboard")
			return
		}
	}
	proposedHotkey := item.Hotkey
	if req.Hotkey != nil {
		proposedHotkey = normalizeHotkey(*req.Hotkey)
	}
	proposedHotkeyLabel := item.HotkeyLabel
	if req.HotkeyLabel != nil {
		proposedHotkeyLabel = *req.HotkeyLabel
	}
	conflict, err := itemHotkeyConflicts(r.Context(), h.db, targetDashboard.OwnerID, proposedHotkey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if conflict {
		writeError(w, http.StatusConflict, hotkeyConflictError(proposedHotkey, proposedHotkeyLabel).Error())
		return
	}
	if req.Title != nil {
		item.Title = *req.Title
	}
	if req.Description != nil {
		item.Description = *req.Description
	}
	if req.URL != nil {
		if err := ValidateItemURL(*req.URL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		item.URL = *req.URL
	}
	if req.Icon != nil {
		item.Icon = *req.Icon
	}
	if req.IconDark != nil {
		item.IconDark = *req.IconDark
	}
	if req.PingEnabled != nil {
		item.PingEnabled = *req.PingEnabled
	}
	if req.PingOnlyDown != nil {
		item.PingOnlyDown = *req.PingOnlyDown
	}
	if req.PingURL != nil {
		item.PingURL = strings.TrimSpace(*req.PingURL)
	}
	if req.PingSkipTLS != nil {
		item.PingSkipTLS = *req.PingSkipTLS
	}
	if req.Hotkey != nil {
		item.Hotkey = normalizeHotkey(*req.Hotkey)
	}
	if req.HotkeyLabel != nil {
		item.HotkeyLabel = *req.HotkeyLabel
	}
	if req.Position != nil {
		item.Position = *req.Position
	}
	if req.GroupID != nil {
		item.GroupID = *req.GroupID
	}
	if req.OpenInNewTab != nil {
		if string(req.OpenInNewTab) == "null" {
			item.OpenInNewTab = nil
		} else if err := json.Unmarshal(req.OpenInNewTab, &item.OpenInNewTab); err != nil {
			writeError(w, http.StatusBadRequest, "openInNewTab must be boolean or null")
			return
		}
	}
	if _, err := h.db.NewUpdate().Model(item).WherePK().Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *GroupItemHandler) DeleteItem(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	item := new(models.Item)
	if err := h.db.NewSelect().Model(item).Where("id = ?", id).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", item.GroupID).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	if _, ok := h.canEditDashboard(r, g.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	if _, err := h.db.NewDelete().Model(item).WherePK().Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Batch layout update after DnD
type layoutUpdateReq struct {
	Groups []struct {
		ID       string `json:"id"`
		Position int    `json:"position"`
	} `json:"groups"`
	Items []struct {
		ID       string `json:"id"`
		GroupID  string `json:"groupId"`
		Position int    `json:"position"`
	} `json:"items"`
}

func (h *GroupItemHandler) UpdateLayout(w http.ResponseWriter, r *http.Request) {
	dashboardID := chi.URLParam(r, "dashboardID")
	if _, ok := h.canEditDashboard(r, dashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var req layoutUpdateReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	ctx := r.Context()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback()
	for _, g := range req.Groups {
		if _, err := tx.NewUpdate().Model((*models.Group)(nil)).
			Set("position = ?", g.Position).
			Where("id = ? AND dashboard_id = ?", g.ID, dashboardID).
			Exec(ctx); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	for _, it := range req.Items {
		targetExists, err := tx.NewSelect().Model((*models.Group)(nil)).
			Where("id = ? AND dashboard_id = ?", it.GroupID, dashboardID).
			Exists(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !targetExists {
			writeError(w, http.StatusBadRequest, "item target group is outside the dashboard")
			return
		}
		if _, err := tx.NewUpdate().Model((*models.Item)(nil)).
			Set("position = ?", it.Position).
			Set("group_id = ?", it.GroupID).
			Where("id = ?", it.ID).
			Where("group_id IN (SELECT id FROM groups WHERE dashboard_id = ?)", dashboardID).
			Exec(ctx); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *GroupItemHandler) CloneGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", id).Relation("Items", func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.OrderExpr("position ASC")
	}).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, ok := h.canEditDashboard(r, g.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var maxPos int
	_ = h.db.NewSelect().Model((*models.Group)(nil)).ColumnExpr("COALESCE(MAX(position), -1)").Where("dashboard_id = ?", g.DashboardID).Scan(r.Context(), &maxPos)
	ng := &models.Group{
		ID: uuid.NewString(), DashboardID: g.DashboardID,
		Title: g.Title + " (copy)", Description: g.Description, Icon: g.Icon, IconDark: g.IconDark,
		ItemSize: g.ItemSize, Position: maxPos + 1, OpenInNewTab: g.OpenInNewTab,
	}
	if _, err := h.db.NewInsert().Model(ng).Exec(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i, it := range g.Items {
		ni := &models.Item{
			ID: uuid.NewString(), GroupID: ng.ID,
			Title: it.Title, Description: it.Description, URL: it.URL,
			Icon: it.Icon, IconDark: it.IconDark, PingEnabled: it.PingEnabled,
			PingOnlyDown: it.PingOnlyDown, PingURL: it.PingURL, PingSkipTLS: it.PingSkipTLS,
			Hotkey: it.Hotkey, HotkeyLabel: it.HotkeyLabel, Position: i, OpenInNewTab: it.OpenInNewTab,
		}
		if _, err := h.db.NewInsert().Model(ni).Exec(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	_ = h.db.NewSelect().Model(ng).WherePK().Relation("Items").Scan(r.Context())
	writeJSON(w, http.StatusCreated, ng)
}

func (h *GroupItemHandler) CloneGroupToDashboard(w http.ResponseWriter, r *http.Request) {
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", chi.URLParam(r, "id")).Relation("Items", func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.OrderExpr("position ASC")
	}).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	if _, ok := h.canEditDashboard(r, g.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "cannot edit source dashboard")
		return
	}

	var req struct {
		DashboardID string `json:"dashboardId"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.DashboardID) == "" {
		writeError(w, http.StatusBadRequest, "dashboardId required")
		return
	}
	if req.DashboardID == g.DashboardID {
		writeError(w, http.StatusBadRequest, "destination dashboard must be different")
		return
	}
	if _, ok := h.canEditDashboard(r, req.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "cannot edit destination dashboard")
		return
	}

	clone, err := h.cloneGroupToDashboard(r.Context(), g, req.DashboardID)
	if err != nil {
		if errors.Is(err, errHotkeyConflict) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, clone)
}

func (h *GroupItemHandler) cloneGroupToDashboard(ctx context.Context, source *models.Group, dashboardID string) (*models.Group, error) {
	target := new(models.Dashboard)
	if err := h.db.NewSelect().Model(target).Where("id = ?", dashboardID).Scan(ctx); err != nil {
		return nil, err
	}
	for _, item := range source.Items {
		conflict, err := itemHotkeyConflicts(ctx, h.db, target.OwnerID, item.Hotkey)
		if err != nil {
			return nil, err
		}
		if conflict {
			return nil, hotkeyConflictError(item.Hotkey, item.HotkeyLabel)
		}
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var maxPosition int
	if err := tx.NewSelect().Model((*models.Group)(nil)).
		ColumnExpr("COALESCE(MAX(position), -1)").
		Where("dashboard_id = ?", dashboardID).
		Scan(ctx, &maxPosition); err != nil {
		return nil, err
	}
	clone := &models.Group{
		ID:           uuid.NewString(),
		DashboardID:  dashboardID,
		Title:        source.Title,
		Description:  source.Description,
		Icon:         source.Icon,
		IconDark:     source.IconDark,
		ItemSize:     source.ItemSize,
		Position:     maxPosition + 1,
		OpenInNewTab: source.OpenInNewTab,
	}
	if _, err := tx.NewInsert().Model(clone).Exec(ctx); err != nil {
		return nil, err
	}
	for _, item := range source.Items {
		copy := &models.Item{
			ID:           uuid.NewString(),
			GroupID:      clone.ID,
			Title:        item.Title,
			Description:  item.Description,
			URL:          item.URL,
			Icon:         item.Icon,
			IconDark:     item.IconDark,
			PingEnabled:  item.PingEnabled,
			PingOnlyDown: item.PingOnlyDown,
			PingURL:      item.PingURL,
			PingSkipTLS:  item.PingSkipTLS,
			Hotkey:       item.Hotkey,
			HotkeyLabel:  item.HotkeyLabel,
			Position:     item.Position,
			OpenInNewTab: item.OpenInNewTab,
		}
		if _, err := tx.NewInsert().Model(copy).Exec(ctx); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := h.db.NewSelect().Model(clone).WherePK().Relation("Items", func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.OrderExpr("position ASC")
	}).Scan(ctx); err != nil {
		return nil, err
	}
	return clone, nil
}

func (h *GroupItemHandler) CloneItem(w http.ResponseWriter, r *http.Request) {
	h.cloneItem(w, r, "", "")
}

func (h *GroupItemHandler) CloneItemToGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DashboardID string `json:"dashboardId"`
		GroupID     string `json:"groupId"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.DashboardID) == "" || strings.TrimSpace(req.GroupID) == "" {
		writeError(w, http.StatusBadRequest, "dashboardId and groupId required")
		return
	}
	h.cloneItem(w, r, req.DashboardID, req.GroupID)
}

func (h *GroupItemHandler) cloneItem(w http.ResponseWriter, r *http.Request, dashboardID, groupID string) {
	id := chi.URLParam(r, "id")
	item := new(models.Item)
	if err := h.db.NewSelect().Model(item).Where("id = ?", id).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	g := new(models.Group)
	if err := h.db.NewSelect().Model(g).Where("id = ?", item.GroupID).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	if _, ok := h.canEditDashboard(r, g.DashboardID); !ok {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	ctx := r.Context()
	clone := *item
	clone.ID = uuid.NewString()
	if groupID == "" {
		clone.Title += " (copy)"
	} else {
		if dashboardID == g.DashboardID {
			writeError(w, http.StatusBadRequest, "destination dashboard must be different")
			return
		}
		target, ok := h.canEditDashboard(r, dashboardID)
		if !ok {
			writeError(w, http.StatusForbidden, "cannot edit destination dashboard")
			return
		}
		exists, err := h.db.NewSelect().Model((*models.Group)(nil)).
			Where("id = ? AND dashboard_id = ?", groupID, dashboardID).Exists(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !exists {
			writeError(w, http.StatusNotFound, "destination group not found")
			return
		}
		conflict, err := itemHotkeyConflicts(ctx, h.db, target.OwnerID, item.Hotkey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if conflict {
			writeError(w, http.StatusConflict, hotkeyConflictError(item.Hotkey, item.HotkeyLabel).Error())
			return
		}
		clone.GroupID = groupID
	}
	if err := h.db.NewSelect().Model((*models.Item)(nil)).ColumnExpr("COALESCE(MAX(position), -1) + 1").
		Where("group_id = ?", clone.GroupID).Scan(ctx, &clone.Position); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := h.db.NewInsert().Model(&clone).Exec(ctx); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, &clone)
}

func (h *GroupItemHandler) PingItem(w http.ResponseWriter, r *http.Request) {
	item := new(models.Item)
	if err := h.db.NewSelect().Model(item).Where("id = ?", chi.URLParam(r, "id")).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	group := new(models.Group)
	if err := h.db.NewSelect().Model(group).Where("id = ?", item.GroupID).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	dashboard := new(models.Dashboard)
	if err := h.db.NewSelect().Model(dashboard).Where("id = ?", group.DashboardID).Scan(r.Context()); err != nil {
		writeError(w, http.StatusNotFound, "dashboard not found")
		return
	}
	if !canView(auth.UserFromContext(r.Context()), dashboard) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	if !item.PingEnabled {
		writeError(w, http.StatusBadRequest, "ping is disabled for this item")
		return
	}
	pingURL := strings.TrimSpace(item.PingURL)
	if pingURL == "" {
		pingURL = item.URL
	}
	parsed, err := url.ParseRequestURI(pingURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"reachable": false})
		return
	}

	reachable := false
	httpClient := h.httpClient
	if item.PingSkipTLS {
		httpClient = h.insecureHTTPClient
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodHead, parsed.String(), nil)
	if err == nil {
		resp, requestErr := httpClient.Do(req)
		fallbackToGET := requestErr != nil
		if requestErr == nil {
			resp.Body.Close()
			// Some services reject HEAD with 400 or 401 instead of 405/501.
			// Confirm any error response with GET before marking them down.
			if resp.StatusCode >= http.StatusBadRequest {
				fallbackToGET = true
			} else {
				reachable = resp.StatusCode >= 200 && resp.StatusCode < 400
			}
		}
		if fallbackToGET {
			getReq, getErr := http.NewRequestWithContext(r.Context(), http.MethodGet, parsed.String(), nil)
			if getErr == nil {
				getReq.Header.Set("Range", "bytes=0-0")
				getResp, getRequestErr := httpClient.Do(getReq)
				if getRequestErr == nil {
					getResp.Body.Close()
					reachable = getResp.StatusCode >= 200 && getResp.StatusCode < 400
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"reachable": reachable})
}
