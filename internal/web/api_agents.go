package web

import (
	"context"
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

// REST пула агентов: взять и вернуть имя (общий токен или администратор), управление — администратору в интерфейсе.
func (a *app) routesAgents(mux *router) {
	mux.api("POST /agents/claim", a.apiAgentClaim)
	mux.api("POST /agents/release", a.apiAgentRelease)
	mux.api("GET /agents", a.apiAgents)
	mux.api("POST /agents/cleanup", a.apiAgentCleanup)
	mux.api("GET /agents/settings", a.apiAgentSettings)
	mux.api("PUT /agents/settings", a.apiAgentSettingsPut)
	mux.api("PUT /agents/{id}/role", a.apiAgentRole)
}

// claimPath — маршруты, где подписи ещё нет: по ним её берут и возвращают.
func claimPath(p string) bool {
	p = canonAPIPath(p)
	return p == "/api/agents/claim" || p == "/api/agents/release"
}

// cardKey — ключ карточки по номеру или ключу; пусто — без карточки.
func cardKey(ctx context.Context, svc *service.Service, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	id, err := svc.Ref(ctx, ref)
	if err != nil {
		return "", err
	}
	t, err := svc.Tasks().Get(ctx, id)
	if err != nil {
		return "", err
	}
	return t.Key, nil
}

// ownName — пишущий по личному токену имя не берёт и не возвращает: токен его уже называет.
func ownName(r *http.Request) error {
	if tokenUserOf(r) != nil {
		return i18n.Forbidden("err.agents.personal_token")
	}
	return nil
}

func (a *app) apiAgentClaim(w http.ResponseWriter, r *http.Request) {
	var in service.ClaimInputDTO
	err := ownName(r)
	if err == nil {
		err = readJSON(r, &in)
	}
	if err == nil {
		in.Card, err = cardKey(r.Context(), a.svc, in.Card)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.svc.Agents().Claim(r.Context(), in)
	reply(w, r, http.StatusOK, out, err)
}

func (a *app) apiAgentRelease(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	err := ownName(r)
	if err == nil {
		err = readJSON(r, &in)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, okReply, a.svc.Agents().Release(r.Context(), in.Name))
}

func (a *app) apiAgents(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.svc.Agents().List(r.Context())
	reply(w, r, http.StatusOK, out, err)
}

func (a *app) apiAgentCleanup(w http.ResponseWriter, r *http.Request) {
	var in service.CleanupInputDTO
	err := cookieAdmin(r)
	if err == nil {
		err = readJSON(r, &in)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.svc.Agents().Cleanup(r.Context(), in, langOf(r))
	reply(w, r, http.StatusOK, out, err)
}

type agentSettings struct {
	LeaseMinutes int `json:"lease_minutes"`
}

func (a *app) apiAgentSettings(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	n, err := a.svc.Agents().LeaseMinutes(r.Context())
	reply(w, r, http.StatusOK, agentSettings{n}, err)
}

func (a *app) apiAgentSettingsPut(w http.ResponseWriter, r *http.Request) {
	var in agentSettings
	err := cookieAdmin(r)
	if err == nil {
		err = readJSON(r, &in)
	}
	if err == nil {
		err = a.svc.Agents().SetLeaseMinutes(r.Context(), in.LeaseMinutes)
	}
	reply(w, r, http.StatusOK, in, err)
}

func (a *app) apiAgentRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role string `json:"agent_role"`
	}
	err := cookieAdmin(r)
	var id int64
	if err == nil {
		if id, err = strconv.ParseInt(r.PathValue("id"), 10, 64); err != nil {
			err = i18n.Invalid("err.users.bad_number", r.PathValue("id"))
		}
	}
	if err == nil {
		err = readJSON(r, &in)
	}
	if err == nil {
		err = a.svc.Agents().SetRole(r.Context(), id, in.Role)
	}
	reply(w, r, http.StatusOK, okReply, err)
}
