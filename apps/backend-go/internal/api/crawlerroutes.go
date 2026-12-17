package api

import (
	"io"
	"net/http"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
)

// crawlerRoutes is the "which crawler fetches pages" setting: OpenGTM's own or
// ReplyNodes. The setting is global; whether a ReplyNodes key exists, and so
// which crawler is in use, depends on the workspace asking.
type crawlerRoutes struct {
	settingsRoutes
	secrets crawler.Secrets
}

func (c crawlerRoutes) get(w http.ResponseWriter, r *http.Request) {
	wc, ok := identity.WorkspaceFrom(r.Context())
	if !ok {
		c.fail(w, "crawler context")
		return
	}
	st, err := crawler.Status(r.Context(), c.secrets, wc.WorkspaceID)
	if err != nil {
		c.fail(w, "crawler get")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (c crawlerRoutes) put(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSettingsBody))
	if err != nil {
		httpx.Detail(w, http.StatusRequestEntityTooLarge, "Request body too large")
		return
	}
	obj, errs := decodeBodyObject(raw)
	if errs != nil {
		httpx.ValidationError(w, errs...)
		return
	}
	// Store and answer with our own constants, never the submitted string.
	var choice string
	switch obj["crawler"] {
	case crawler.Builtin:
		choice = crawler.Builtin
	case crawler.ReplyNodes:
		choice = crawler.ReplyNodes
	default:
		httpx.ValidationError(w, httpx.FieldError{Type: "literal_error", Loc: []any{"body", "crawler"},
			Msg: "Input should be 'opengtm' or 'replynodes'", Input: obj["crawler"]})
		return
	}
	if err := c.app.Set(r.Context(), crawler.SettingKey, choice); err != nil {
		c.fail(w, "crawler put")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "crawler": choice})
}
