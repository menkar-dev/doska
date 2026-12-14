package web

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// uploadTimeout — сколько ждать тело одной загрузки.
const uploadTimeout = 10 * time.Minute

// Вложения по REST:
//
//	GET    /api/v1/issues/{id}/attachments         — список
//	POST   /api/v1/issues/{id}/attachments?author=  — тело — сам файл, имя в X-Filename (URL-кодированное)
//	GET    /api/v1/attachments/{id}                — описание
//	GET    /api/v1/attachments/{id}/raw            — содержимое (картинки — inline, остальное — скачать)
//	DELETE /api/v1/attachments/{id}?author=        — по токену только своё
func (a *app) routesAttach(mux *router) {
	mux.api("GET /issues/{id}/attachments", a.apiAttachList)
	mux.api("POST /issues/{id}/attachments", a.apiAttachPut)
	mux.api("GET /attachments/{id}", a.apiAttachGet)
	mux.api("GET /attachments/{id}/raw", a.apiAttachRaw)
	mux.api("DELETE /attachments/{id}", a.apiAttachDelete)
}

func (a *app) apiAttachList(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ss := newSorts("created", func(x *service.AttachmentDTO) []string { return []string{x.CreatedAt} }).
		add("-created", func(x *service.AttachmentDTO) []string { return []string{ksd(x.CreatedAt)} }).
		add("name", func(x *service.AttachmentDTO) []string { return []string{ks(x.Name)} }).
		add("-name", func(x *service.AttachmentDTO) []string { return []string{ksd(ks(x.Name))} }).
		add("size", func(x *service.AttachmentDTO) []string { return []string{kn(x.Size)} }).
		add("-size", func(x *service.AttachmentDTO) []string { return []string{knd(x.Size)} })
	listPage(w, r, ss, func(x *service.AttachmentDTO) string { return itoa(x.ID) },
		func() ([]*service.AttachmentDTO, error) { return a.svc.Attachments().List(r.Context(), id) }, nil)
}

// apiAttachPut — тело запроса — файл как есть; X-Filename обязателен (см. isUpload).
func (a *app) apiAttachPut(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	raw := r.Header.Get("X-Filename")
	if raw == "" {
		writeErr(w, r, i18n.Invalid("err.attach.need_filename"))
		return
	}
	name, err := url.PathUnescape(raw)
	if err != nil {
		writeErr(w, r, i18n.Invalid("err.attach.filename_header", err))
		return
	}
	if max, ok := a.svc.Attachments().Limits(); ok {
		r.Body = http.MaxBytesReader(w, r.Body, max+1)
	}
	// Общий ReadTimeout сервера (30 с) рассчитан на JSON; файл на медленном
	// канале идёт дольше — только этому запросу граница отодвигается.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(uploadTimeout))
	rc.SetWriteDeadline(time.Now().Add(uploadTimeout + time.Minute))
	at, err := a.svc.Attachments().Attach(r.Context(), id, service.AttachInputDTO{Name: name, Author: r.URL.Query().Get("author"), Body: r.Body})
	reply(w, r, http.StatusCreated, at, err)
}

func attachID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, i18n.Invalid("err.attach.bad_number", r.PathValue("id"))
	}
	return id, nil
}

func (a *app) apiAttachGet(w http.ResponseWriter, r *http.Request) {
	id, err := attachID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	at, err := a.svc.Attachments().Get(r.Context(), id)
	reply(w, r, http.StatusOK, at, err)
}

// apiAttachRaw — содержимое. Inline отдаются только безопасные растровые картинки, остальное —
// octet-stream и «скачать»; песочница CSP не даёт ничему исполниться.
func (a *app) apiAttachRaw(w http.ResponseWriter, r *http.Request) {
	id, err := attachID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	at, err := a.svc.Attachments().Get(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if _, ok := a.svc.Attachments().Limits(); !ok {
		writeErr(w, r, store.ErrNoFiles)
		return
	}
	f, err := a.svc.Attachments().Open(at)
	if err != nil {
		writeErr(w, r, fmt.Errorf("attachment file #%d: %w", at.ID, err))
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400, immutable")
	disp := "attachment"
	if at.Image {
		h.Set("Content-Type", at.Mime)
		disp = "inline"
	} else {
		h.Set("Content-Type", "application/octet-stream")
	}
	h.Set("Content-Disposition", fmt.Sprintf(`%s; filename*=UTF-8''%s`, disp, url.PathEscape(at.Name)))
	h.Set("Content-Length", strconv.FormatInt(at.Size, 10))
	io.Copy(w, f)
}

func (a *app) apiAttachDelete(w http.ResponseWriter, r *http.Request) {
	id, err := attachID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.svc.Attachments().Delete(r.Context(), id, r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}
