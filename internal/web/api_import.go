package web

// REST импорта из CSV. Тело — multipart: часть options (JSON) и часть file. Файл читается в память и нигде не
// сохраняется.

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/intake"
	"github.com/menkar-dev/doska/internal/service"
)

// importHeader — нестандартный заголовок требует preflight: подделать запрос с чужого сайта нельзя.
const importHeader = "X-Doska-Import"

const (
	importOptionsMax = 4 << 20
	importTimeout    = 10 * time.Minute
)

func (a *app) routesImport(mux *router) {
	mux.api("POST /imports/analyze", a.apiImportAnalyze)
	mux.api("POST /imports/preview", a.apiImportPreview)
	mux.api("POST /imports", a.apiImportRun)
}

func isImport(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	path := canonAPIPath(r.URL.Path)
	return err == nil && mt == "multipart/form-data" && r.Method == http.MethodPost && r.Header.Get(importHeader) != "" &&
		(path == "/api/imports" || strings.HasPrefix(path, "/api/imports/"))
}

// readImport проверяет право раньше, чем читает тело.
func (a *app) readImport(w http.ResponseWriter, r *http.Request) (data []byte, o service.ImportOptionsDTO, err error) {
	if err = a.svc.Import().Allowed(r.Context()); err != nil {
		return
	}
	if !isImport(r) {
		err = i18n.ErrUnsupportedMedia
		return
	}
	// Общий ReadTimeout сервера рассчитан на JSON.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(importTimeout))
	rc.SetWriteDeadline(time.Now().Add(importTimeout))
	r.Body = http.MaxBytesReader(w, r.Body, intake.MaxBytes+importOptionsMax+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		err = i18n.Invalid("err.import.form")
		return
	}
	seen := false
	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			err = importBodyErr(perr)
			return
		}
		max := int64(0)
		switch part.FormName() {
		case "options":
			max = importOptionsMax
		case "file":
			max, seen = intake.MaxBytes, true
		default:
			err = i18n.Invalid("err.import.form")
			return
		}
		b, rerr := io.ReadAll(io.LimitReader(part, max+1))
		if rerr != nil {
			err = importBodyErr(rerr)
			return
		}
		if int64(len(b)) > max {
			err = intake.ErrTooLarge()
			return
		}
		if part.FormName() == "file" {
			data = b
		} else if json.Unmarshal(b, &o) != nil {
			err = i18n.Invalid("err.import.form")
			return
		}
	}
	if !seen {
		err = i18n.Invalid("err.import.form")
	}
	return
}

func importBodyErr(err error) error {
	var big *http.MaxBytesError
	if errors.As(err, &big) {
		return intake.ErrTooLarge()
	}
	return i18n.Invalid("err.import.form")
}

func (a *app) apiImportAnalyze(w http.ResponseWriter, r *http.Request) {
	data, o, err := a.readImport(w, r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	res, err := a.svc.Import().Analyze(r.Context(), data, o)
	reply(w, r, http.StatusOK, res, err)
}

func (a *app) apiImportPreview(w http.ResponseWriter, r *http.Request) {
	data, o, err := a.readImport(w, r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	res, err := a.svc.Import().Preview(r.Context(), data, o)
	reply(w, r, http.StatusOK, res, err)
}

func (a *app) apiImportRun(w http.ResponseWriter, r *http.Request) {
	data, o, err := a.readImport(w, r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	res, err := a.svc.Import().Run(r.Context(), data, o)
	reply(w, r, http.StatusCreated, res, err)
}
