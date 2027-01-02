package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const (
	callTimeout   = 15 * time.Second
	streamSilence = 45 * time.Second
	maxAnswer     = 1 << 20
	protocol      = 1
)

type board struct {
	base    string
	token   string
	hc      *http.Client
	silence time.Duration
	// the token of the agents, for the ordinary sessions behind the bridge
	agent string
	// MCP answers may take long, but not forever.
	bridge *http.Client
}

func newBoard(c Credential) *board {
	local := strings.HasPrefix(c.Board, "http://")
	d := &net.Dialer{Timeout: 7 * time.Second,
		KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 5 * time.Second, Count: 3}}
	tr := &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 7 * time.Second, IdleConnTimeout: 40 * time.Second,
		MaxIdleConnsPerHost: 4, DisableCompression: true, ForceAttemptHTTP2: true,
		HTTP2: &http.HTTP2Config{SendPingTimeout: 20 * time.Second, PingTimeout: 10 * time.Second}}
	if local {
		// localhost may resolve elsewhere: plain http connects to this machine only.
		d.Control = func(_, address string, _ syscall.RawConn) error {
			if h, _, err := net.SplitHostPort(address); err != nil || !loopbackHost(h) {
				return errors.New("plain http to an address outside this computer")
			}
			return nil
		}
	} else {
		tr.Proxy = http.ProxyFromEnvironment
	}
	keep := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	slow := tr.Clone()
	slow.ResponseHeaderTimeout = 3 * time.Minute
	return &board{base: c.Board, token: c.Token, agent: c.Agent, silence: streamSilence,
		hc: &http.Client{Transport: tr, CheckRedirect: keep}, bridge: &http.Client{Transport: slow, CheckRedirect: keep}}
}

type refusal struct {
	Status int
	Code   string
	Text   string
}

func (e *refusal) Error() string { return fmt.Sprintf("the board refused (%d): %s", e.Status, e.Text) }

func refused(err error) (*refusal, bool) {
	var r *refusal
	return r, errors.As(err, &r)
}

type mistake struct{ text string }

func (e *mistake) Error() string { return e.text }

type later struct {
	text string
	wait time.Duration
}

func (e *later) Error() string { return e.text }

func useless(err error) bool {
	var m *mistake
	_, no := refused(err)
	return no || errors.As(err, &m)
}

func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsControl(r), unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// Only the board's own error code counts: a proxy 404 or 401 during a redeploy must not stop an agent.
func answerErr(res *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	var e struct{ Error, Code string }
	json.Unmarshal(b, &e)
	e.Error = oneLine(e.Error)
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return &mistake{"the board address redirects to another one: check it (doska-runner login)"}
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		sec, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return &later{fmt.Sprintf("the board answered %d", res.StatusCode), time.Duration(min(max(sec, 0), 60)) * time.Second}
	case !strings.HasPrefix(e.Code, "err."):
		return fmt.Errorf("the board answered %d", res.StatusCode)
	}
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusNotFound, http.StatusConflict:
		return &refusal{Status: res.StatusCode, Code: e.Code, Text: e.Error}
	}
	return &mistake{fmt.Sprintf("the board answered %d: %s", res.StatusCode, e.Error)}
}

func (b *board) request(ctx context.Context, method, path string, in any) (*http.Request, error) {
	var body io.Reader
	if in != nil {
		j, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(j)
	}
	r, err := http.NewRequestWithContext(ctx, method, b.base+"/api/v1/runner/"+path, body)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+b.token)
	r.Header.Set("Accept-Language", "en")
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	return r, nil
}

func (b *board) do(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := b.request(ctx, method, path, in)
	if err != nil {
		return err
	}
	res, err := b.hc.Do(req)
	if err != nil {
		return plainErr(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return answerErr(res)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out); err != nil {
		return errors.New("the address does not answer like a board: check it")
	}
	return nil
}

func plainErr(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the board does not answer in time")
	}
	return fmt.Errorf("no connection to the board: %w", err)
}

type run struct {
	ID      int64  `json:"id"`
	Issue   string `json:"issue"`
	Project string `json:"project"`
	Agent   string `json:"agent"`
	Role    string `json:"role"`
	State   string `json:"state"`
	Mine    bool   `json:"mine"`
}

type terms struct {
	Heartbeat int `json:"heartbeat_seconds"`
	Lease     int `json:"lease_seconds"`
}

type runList struct {
	terms
	Runs []run `json:"runs"`
}

func (b *board) runs(ctx context.Context) (runList, error) {
	var l runList
	err := b.do(ctx, http.MethodGet, "runs", nil, &l)
	return l, err
}

func (b *board) accepts(ctx context.Context) error {
	return b.read(ctx, b.token, "projects", nil)
}

func (b *board) title(ctx context.Context, token, key string) (string, error) {
	var d struct{ Title string }
	err := b.read(ctx, token, "issues/"+key+"?fields=title", &d)
	return strings.Join(strings.Fields(oneLine(d.Title)), " "), err
}

func (b *board) read(ctx context.Context, token, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+"/api/v1/"+path, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Accept-Language", "en")
	res, err := b.hc.Do(r)
	if err != nil {
		return plainErr(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return answerErr(res)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out)
}

func (b *board) claim(ctx context.Context, id int64, claim string) (run, error) {
	var r run
	err := b.do(ctx, http.MethodPost, fmt.Sprintf("runs/%d/claim", id), map[string]any{"claim": claim}, &r)
	return r, err
}

func (b *board) heartbeat(ctx context.Context, id int64, claim string, running bool) (run, error) {
	var r run
	err := b.do(ctx, http.MethodPost, fmt.Sprintf("runs/%d/heartbeat", id), map[string]any{"claim": claim, "running": running}, &r)
	return r, err
}

func (b *board) finish(ctx context.Context, id int64, claim, outcome, reason string) error {
	return b.do(ctx, http.MethodPost, fmt.Sprintf("runs/%d/finish", id),
		map[string]any{"claim": claim, "outcome": outcome, "reason": reason}, nil)
}

type issued struct {
	Token string `json:"token"`
	Title string `json:"title"`
}

func (b *board) launchToken(ctx context.Context, id int64, claim string) (issued, error) {
	var out issued
	err := b.do(ctx, http.MethodPost, fmt.Sprintf("runs/%d/token", id), map[string]any{"claim": claim}, &out)
	if err == nil && out.Token == "" {
		err = errors.New("the board gave an empty token")
	}
	return out, err
}

func (b *board) postpone(ctx context.Context, id int64, reason string) error {
	return b.do(ctx, http.MethodPost, fmt.Sprintf("runs/%d/defer", id), map[string]any{"reason": reason}, nil)
}

func (b *board) stream(ctx context.Context, on func(event, data string)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silent := errors.New("the board has gone silent")
	watch := time.AfterFunc(b.silence, func() { cancel(silent) })
	defer watch.Stop()
	req, err := b.request(ctx, http.MethodGet, "stream", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := b.hc.Do(req)
	if err != nil {
		if context.Cause(ctx) == silent {
			return silent
		}
		return plainErr(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return answerErr(res)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return errors.New("the address does not answer like a board: check it")
	}
	in := bufio.NewReader(res.Body)
	event, data := "", ""
	for {
		line, err := in.ReadSlice('\n')
		if err != nil {
			if context.Cause(ctx) == silent {
				return silent
			}
			return errors.New("the connection to the board broke")
		}
		watch.Reset(b.silence)
		s := strings.TrimRight(string(line), "\r\n")
		if v, ok := strings.CutPrefix(s, "event:"); ok {
			event = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(s, "data:"); ok {
			data = strings.TrimSpace(v)
		} else if s == "" && event != "" {
			on(event, data)
			if event == "bye" {
				return errors.New("the board closed the stream")
			}
			event, data = "", ""
		}
	}
}

type pause struct {
	d         time.Duration
	min, most time.Duration
}

func (p *pause) after(err error) time.Duration {
	var l *later
	if errors.As(err, &l) {
		return max(p.next(), l.wait)
	}
	return p.next()
}

func (p *pause) next() time.Duration {
	if p.min == 0 {
		p.min, p.most = time.Second, 30*time.Second
	}
	p.d = min(max(p.d*2, p.min), p.most)
	return p.d/2 + rand.N(p.d/2+1)
}

func (p *pause) reset() { p.d = 0 }
