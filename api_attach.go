package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// uploadTimeout — сколько ждать тело одной загрузки.
const uploadTimeout = 10 * time.Minute

// Вложения по REST (Э3.1):
//
//	GET    /api/tasks/{id}/attachments          — список
//	POST   /api/tasks/{id}/attachments?author=  — тело — сам файл, имя в X-Filename (URL-кодированное)
//	GET    /api/attachments/{id}                — описание
//	GET    /api/attachments/{id}/raw            — содержимое (картинки — inline, остальное — скачать)
//	DELETE /api/attachments/{id}?author=        — по токену только своё
func (a *app) routesAttach(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/attachments", a.apiAttachList)
	mux.HandleFunc("POST /api/tasks/{id}/attachments", a.apiAttachPut)
	mux.HandleFunc("GET /api/attachments/{id}", a.apiAttachGet)
	mux.HandleFunc("GET /api/attachments/{id}/raw", a.apiAttachRaw)
	mux.HandleFunc("DELETE /api/attachments/{id}", a.apiAttachDelete)
}

func (a *app) apiAttachList(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	as, err := a.store.Attachments(r.Context(), id)
	reply(w, http.StatusOK, map[string]any{"attachments": as}, err)
}

// apiAttachPut — тело запроса — файл как есть. Заголовок X-Filename
// обязателен: нестандартный заголовок заставляет браузер спросить разрешения
// (preflight) у чужого сайта, так что подсунуть файл формой с другого
// источника нельзя — вдобавок к проверке Origin для входа по cookie.
func (a *app) apiAttachPut(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	raw := r.Header.Get("X-Filename")
	if raw == "" {
		writeErr(w, invalid("the X-Filename header with the file name (URL-encoded) is required"))
		return
	}
	name, err := url.PathUnescape(raw)
	if err != nil {
		writeErr(w, invalid("X-Filename: %v", err))
		return
	}
	if a.store.Files != nil {
		r.Body = http.MaxBytesReader(w, r.Body, a.store.Files.Max+1)
	}
	// Общий ReadTimeout сервера (30 с) рассчитан на JSON; файл на медленном
	// канале идёт дольше — только этому запросу граница отодвигается.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(uploadTimeout))
	rc.SetWriteDeadline(time.Now().Add(uploadTimeout + time.Minute))
	at, err := a.store.Attach(r.Context(), id, name, r.URL.Query().Get("author"), r.Body)
	reply(w, http.StatusCreated, at, err)
}

func attachID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, invalid("attachment number %q", r.PathValue("id"))
	}
	return id, nil
}

func (a *app) apiAttachGet(w http.ResponseWriter, r *http.Request) {
	id, err := attachID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	at, err := a.store.Attachment(r.Context(), id)
	reply(w, http.StatusOK, at, err)
}

// apiAttachRaw — содержимое. Только безопасные растровые картинки отдаются
// inline (для превью); всё прочее — application/octet-stream и «скачать»,
// а песочница CSP не даёт исполниться ничему даже при прямом открытии.
func (a *app) apiAttachRaw(w http.ResponseWriter, r *http.Request) {
	id, err := attachID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	at, err := a.store.Attachment(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if a.store.Files == nil {
		writeErr(w, errNoFiles)
		return
	}
	f, err := a.store.Files.Open(at)
	if err != nil {
		writeErr(w, fmt.Errorf("attachment file #%d: %w", at.ID, err))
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
		writeErr(w, err)
		return
	}
	err = a.store.DeleteAttachment(r.Context(), id, r.URL.Query().Get("author"), authOf(r) != viaBearer)
	reply(w, http.StatusOK, map[string]any{"deleted": id}, err)
}
