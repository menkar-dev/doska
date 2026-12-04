//go:build ui

package main

// Минимальный клиент Chrome DevTools Protocol для UI-тестов (ui_test.go):
// WebSocket по RFC 6455 (только клиентская сторона: маска, фрагменты,
// ping/pong), запуск headless Chrome и сессии страниц в плоском режиме
// (Target.attachToTarget с flatten). Внешних модулей нет намеренно: chromedp
// притащил бы в go.mod десяток зависимостей ради сотни строк, а go.mod
// здесь общий с образом.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- WebSocket ----------

type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func wsDial(raw string) (*wsConn, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("tcp", u.Host, 10*time.Second)
	if err != nil {
		return nil, err
	}
	kb := make([]byte, 16)
	rand.Read(kb)
	key := base64.StdEncoding.EncodeToString(kb)
	req := "GET " + u.RequestURI() + " HTTP/1.1\r\nHost: " + u.Host +
		"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: " + key +
		"\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := c.Write([]byte(req)); err != nil {
		c.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(c, 1<<16)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		c.Close()
		return nil, err
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if resp.StatusCode != http.StatusSwitchingProtocols ||
		resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		c.Close()
		return nil, fmt.Errorf("websocket %s: ответ %s", raw, resp.Status)
	}
	return &wsConn{conn: c, br: br}, nil
}

func (w *wsConn) writeFrame(op byte, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	hdr := []byte{0x80 | op}
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	var mask [4]byte
	rand.Read(mask[:])
	hdr = append(hdr, mask[:]...)
	buf := make([]byte, len(hdr)+n)
	copy(buf, hdr)
	for i, b := range payload {
		buf[len(hdr)+i] = b ^ mask[i%4]
	}
	_, err := w.conn.Write(buf)
	return err
}

func (w *wsConn) readMessage() ([]byte, error) {
	var msg []byte
	for {
		var h [2]byte
		if _, err := io.ReadFull(w.br, h[:]); err != nil {
			return nil, err
		}
		fin, op, masked := h[0]&0x80 != 0, h[0]&0x0F, h[1]&0x80 != 0
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(w.br, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(w.br, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.br, mask[:]); err != nil {
				return nil, err
			}
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(w.br, payload); err != nil {
			return nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
		switch op {
		case 0x8: // close
			w.writeFrame(0x8, nil)
			return nil, io.EOF
		case 0x9: // ping
			w.writeFrame(0xA, payload)
			continue
		case 0xA: // pong
			continue
		}
		msg = append(msg, payload...)
		if fin {
			return msg, nil
		}
	}
}

// ---------- CDP ----------

type cdpMsg struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    string `json:"data"`
	} `json:"error,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

type cdpConn struct {
	ws       *wsConn
	mu       sync.Mutex
	seq      int64
	pending  map[int64]chan cdpMsg
	handlers map[string]func(cdpMsg) // события по sessionId
	closed   chan struct{}
}

func newCDP(ws *wsConn) *cdpConn {
	c := &cdpConn{ws: ws, pending: map[int64]chan cdpMsg{}, handlers: map[string]func(cdpMsg){}, closed: make(chan struct{})}
	go c.loop()
	return c
}

func (c *cdpConn) loop() {
	defer close(c.closed)
	for {
		b, err := c.ws.readMessage()
		if err != nil {
			c.mu.Lock()
			for _, ch := range c.pending {
				close(ch)
			}
			c.pending = nil
			c.mu.Unlock()
			return
		}
		var m cdpMsg
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		c.mu.Lock()
		h := c.handlers[m.SessionID]
		c.mu.Unlock()
		if h != nil {
			h(m)
		}
	}
}

// call — команда CDP; session "" — сам браузер. Обработчики событий
// вызываются из читающей горутины: из них call звать нельзя (взаимная
// блокировка), только из отдельной горутины.
func (c *cdpConn) call(ctx context.Context, session, method string, params, out any) error {
	c.mu.Lock()
	if c.pending == nil {
		c.mu.Unlock()
		return fmt.Errorf("%s: соединение с Chrome закрыто", method)
	}
	c.seq++
	id := c.seq
	ch := make(chan cdpMsg, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	body, err := json.Marshal(struct {
		ID        int64  `json:"id"`
		Method    string `json:"method"`
		Params    any    `json:"params,omitempty"`
		SessionID string `json:"sessionId,omitempty"`
	}{id, method, params, session})
	if err != nil {
		return err
	}
	if err := c.ws.writeFrame(0x1, body); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return fmt.Errorf("%s: соединение с Chrome закрыто", method)
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %s %s", method, m.Error.Message, m.Error.Data)
		}
		if out != nil {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

// ---------- браузер ----------

var errNoChrome = errors.New("не найден Chrome, Chromium или Edge")

// findChrome — CHROME из окружения, иначе стандартные места установки.
func findChrome() string {
	if p := os.Getenv("CHROME"); p != "" {
		return p
	}
	var cands []string
	switch runtime.GOOS {
	case "windows":
		for _, rel := range []string{`Google\Chrome\Application\chrome.exe`, `Chromium\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`} {
			for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
				if base := os.Getenv(env); base != "" {
					cands = append(cands, filepath.Join(base, rel))
				}
			}
		}
	case "darwin":
		cands = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	default:
		for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome", "microsoft-edge"} {
			if p, err := exec.LookPath(n); err == nil {
				return p
			}
		}
	}
	for _, p := range cands {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

type browser struct {
	path   string
	cmd    *exec.Cmd
	dir    string
	cdp    *cdpConn
	guard  io.Closer // убивает Chrome вместе с тестом, даже если тест упал (job object / pdeathsig)
	stderr *bytes.Buffer
	exited chan struct{}
}

func launchBrowser() (*browser, error) {
	path := findChrome()
	if path == "" {
		return nil, errNoChrome
	}
	dir, err := os.MkdirTemp("", "taskboard-ui-chrome-")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + dir,
		"--no-first-run", "--no-default-browser-check", "--disable-gpu", "--disable-extensions",
		"--disable-sync", "--disable-background-networking", "--disable-component-update",
		"--disable-background-timer-throttling", "--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows", "--disable-features=Translate,MediaRouter",
		"--mute-audio", "--window-size=1440,900",
	}
	if runtime.GOOS == "linux" {
		args = append(args, "--disable-dev-shm-usage")
		if os.Geteuid() == 0 { // в контейнере CI под root песочница Chrome не стартует
			args = append(args, "--no-sandbox")
		}
	}
	args = append(args, "about:blank")
	cmd := exec.Command(path, args...)
	b := &browser{path: path, cmd: cmd, dir: dir, stderr: &bytes.Buffer{}}
	cmd.Stderr = &limitedWriter{b: b.stderr, max: 64 << 10}
	prepareKill(cmd)
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	b.guard = guardProcess(cmd)
	b.exited = make(chan struct{})
	go func() { cmd.Wait(); close(b.exited) }()

	// Порт отладки Chrome пишет в DevToolsActivePort (порт 0 — свободный выбирает сам).
	var wsURL string
	deadline := time.Now().Add(30 * time.Second)
	for wsURL == "" {
		if raw, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) == 2 {
				if _, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil {
					wsURL = "ws://127.0.0.1:" + strings.TrimSpace(lines[0]) + strings.TrimSpace(lines[1])
					break
				}
			}
		}
		select {
		case <-b.exited:
			b.cleanup()
			return nil, fmt.Errorf("%s завершился на старте: %s", path, b.stderr.String())
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			b.close()
			return nil, fmt.Errorf("%s: нет DevToolsActivePort за 30 с: %s", path, b.stderr.String())
		}
	}
	ws, err := wsDial(wsURL)
	if err != nil {
		b.close()
		return nil, err
	}
	b.cdp = newCDP(ws)
	return b, nil
}

// close закрывает Chrome: вежливо (Browser.close), затем силой, затем
// удаляет профиль. Вызывается из TestMain — браузер не переживает прогон.
func (b *browser) close() {
	if b.cdp != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		b.cdp.call(ctx, "", "Browser.close", nil, nil)
		cancel()
		b.cdp.ws.conn.Close()
	}
	select {
	case <-b.exited:
	case <-time.After(5 * time.Second):
		b.cmd.Process.Kill()
		<-b.exited
	}
	b.cleanup()
}

func (b *browser) cleanup() {
	if b.guard != nil {
		b.guard.Close() // job object: закрытие добивает дочерние процессы Chrome
	}
	for i := 0; i < 20; i++ { // Windows держит файлы профиля, пока не умрут дочерние процессы
		if os.RemoveAll(b.dir) == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

type limitedWriter struct {
	mu  sync.Mutex
	b   *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if room := w.max - w.b.Len(); room > 0 {
		if len(p) > room {
			w.b.Write(p[:room])
		} else {
			w.b.Write(p)
		}
	}
	return len(p), nil
}

// ---------- страница ----------

// page — вкладка в своём контексте браузера (свои cookie): тесты не
// делят вход и хранилище.
type page struct {
	b     *browser
	ctxID string
	sid   string

	mu         sync.Mutex
	exceptions []string
	console    []string
	dialogs    []string
	promptText string
	dismiss    bool // следующий confirm/prompt — «Отмена»
}

func (b *browser) newPage(ctx context.Context, initScript string) (*page, error) {
	p := &page{b: b}
	var bc struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err := b.cdp.call(ctx, "", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true}, &bc); err != nil {
		return nil, err
	}
	p.ctxID = bc.BrowserContextID
	var tg struct {
		TargetID string `json:"targetId"`
	}
	if err := b.cdp.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": p.ctxID}, &tg); err != nil {
		p.close()
		return nil, err
	}
	var at struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.cdp.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": tg.TargetID, "flatten": true}, &at); err != nil {
		p.close()
		return nil, err
	}
	p.sid = at.SessionID
	b.cdp.mu.Lock()
	b.cdp.handlers[p.sid] = p.event
	b.cdp.mu.Unlock()
	for _, c := range []struct {
		m string
		p any
	}{
		{"Page.enable", nil},
		{"Runtime.enable", nil},
		{"DOM.enable", nil},
		{"Log.enable", nil},
		{"Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}},
		// Светлая тема явно: у системы (и CI) своя, а цвета сверяются точно.
		{"Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": "light"}}}},
		// Светлая тема явно: у системы (и CI) своя, а цвета сверяются точно.
		{"Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": "light"}}}},
	} {
		if err := p.call(ctx, c.m, c.p, nil); err != nil {
			p.close()
			return nil, err
		}
	}
	if initScript != "" {
		if err := p.call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": initScript}, nil); err != nil {
			p.close()
			return nil, err
		}
	}
	return p, nil
}

func (p *page) call(ctx context.Context, method string, params, out any) error {
	return p.b.cdp.call(ctx, p.sid, method, params, out)
}

func (p *page) event(m cdpMsg) {
	switch m.Method {
	case "Runtime.exceptionThrown":
		var e struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				URL       string `json:"url"`
				Line      int    `json:"lineNumber"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		json.Unmarshal(m.Params, &e)
		d := e.ExceptionDetails
		msg := d.Exception.Description
		if msg == "" {
			msg = d.Text
		}
		p.mu.Lock()
		p.exceptions = append(p.exceptions, fmt.Sprintf("%s (%s:%d)", msg, d.URL, d.Line+1))
		p.mu.Unlock()
	case "Runtime.consoleAPICalled":
		var e struct {
			Type string `json:"type"`
			Args []struct {
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		json.Unmarshal(m.Params, &e)
		if e.Type != "error" && e.Type != "warning" {
			return
		}
		var parts []string
		for _, a := range e.Args {
			if a.Value != nil {
				parts = append(parts, fmt.Sprint(a.Value))
			} else {
				parts = append(parts, a.Description)
			}
		}
		p.mu.Lock()
		p.console = append(p.console, e.Type+": "+strings.Join(parts, " "))
		p.mu.Unlock()
	case "Log.entryAdded":
		// Нарушение CSP — тоже баг страницы: заблокированный скрипт или стиль
		// молча ломает интерфейс.
		var e struct {
			Entry struct {
				Source string `json:"source"`
				Level  string `json:"level"`
				Text   string `json:"text"`
			} `json:"entry"`
		}
		json.Unmarshal(m.Params, &e)
		if strings.Contains(e.Entry.Text, "Content Security Policy") {
			p.mu.Lock()
			p.exceptions = append(p.exceptions, "CSP: "+e.Entry.Text)
			p.mu.Unlock()
		}
	case "Page.javascriptDialogOpening":
		var e struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		json.Unmarshal(m.Params, &e)
		p.mu.Lock()
		p.dialogs = append(p.dialogs, e.Type+": "+e.Message)
		accept, text := !p.dismiss, p.promptText
		p.dismiss = false
		p.mu.Unlock()
		// Ответ — из отдельной горутины: здесь читающая горутина CDP.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			params := map[string]any{"accept": accept}
			if e.Type == "prompt" {
				params["promptText"] = text
			}
			p.call(ctx, "Page.handleJavaScriptDialog", params, nil)
		}()
	}
}

func (p *page) close() {
	if p.sid != "" {
		p.b.cdp.mu.Lock()
		delete(p.b.cdp.handlers, p.sid)
		p.b.cdp.mu.Unlock()
	}
	if p.ctxID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		p.b.cdp.call(ctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": p.ctxID}, nil)
		cancel()
	}
}

// evalResult — Runtime.evaluate с returnByValue.
type evalResult struct {
	Result struct {
		Type        string          `json:"type"`
		Value       json.RawMessage `json:"value"`
		ObjectID    string          `json:"objectId"`
		Description string          `json:"description"`
	} `json:"result"`
	ExceptionDetails *struct {
		Text      string `json:"text"`
		Exception struct {
			Description string `json:"description"`
		} `json:"exception"`
	} `json:"exceptionDetails"`
}

func (p *page) eval(ctx context.Context, expr string, byValue bool) (*evalResult, error) {
	var r evalResult
	err := p.call(ctx, "Runtime.evaluate", map[string]any{
		"expression": expr, "awaitPromise": true, "returnByValue": byValue, "userGesture": true,
	}, &r)
	if err != nil {
		return nil, err
	}
	if d := r.ExceptionDetails; d != nil {
		msg := d.Exception.Description
		if msg == "" {
			msg = d.Text
		}
		return nil, fmt.Errorf("JS: %s", msg)
	}
	return &r, nil
}
