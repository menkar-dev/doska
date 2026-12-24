package issue

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// RunnerTokenScheme — токен программы запуска: «dsr_<prefix>_<secret>», форма личного токена, но своя таблица. Личным
// он не станет ни при какой ошибке проверки прав.
const RunnerTokenScheme = "dsr_"

// Runner — программа запуска на чьём-то компьютере.
type Runner struct {
	ID         int64
	Name       string
	Prefix     string
	Projects   []string
	CreatedBy  string
	CreatedAt  string
	LastSeenAt string
	RevokedAt  string
}

func runnerSubject(id int64) string { return fmt.Sprintf("runner:%d", id) }

// CreateRunner заводит программу для проекта; секрет — только в ответе.
func CreateRunner(ctx context.Context, units UserUnits, p Person, now time.Time, name, project string) (*Runner, string, error) {
	if err := p.check(); err != nil {
		return nil, "", err
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxTokenName {
		return nil, "", i18n.Invalid("err.tokens.name", maxTokenName)
	}
	prefix, err := randHex(tokenPrefix)
	if err != nil {
		return nil, "", err
	}
	secret, err := randHex(tokenSecret)
	if err != nil {
		return nil, "", err
	}
	r := &Runner{Name: name, Prefix: prefix, Projects: []string{project}, CreatedBy: p.name, CreatedAt: stampOf(now)}
	err = units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		if r.ID, err = rt.InsertRunner(ctx, *r, hashSecret(secret)); err != nil {
			return err
		}
		if err := rt.SetRunnerProject(ctx, r.ID, project, true); err != nil {
			return err
		}
		return u.Audit(ctx, p.name, runnerSubject(r.ID), Ev("au.runner_created", name, project))
	})
	if err != nil {
		return nil, "", err
	}
	return r, RunnerTokenScheme + prefix + "_" + secret, nil
}

func liveRunner(ctx context.Context, rt RunRepo, id int64) (*Runner, error) {
	r, found, err := rt.RunnerByID(ctx, id)
	if err == nil && (!found || r.RevokedAt != "") {
		err = i18n.NotFound("err.nf.runner", id)
	}
	return r, err
}

// RevokeRunner отзывает токен программы. Её запуски станут потерянными, если агент ещё работал.
func RevokeRunner(ctx context.Context, units UserUnits, p Person, now time.Time, id int64) error {
	if err := p.check(); err != nil {
		return err
	}
	return units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		r, err := liveRunner(ctx, rt, id)
		if err != nil {
			return err
		}
		if err := rt.RevokeRunner(ctx, id, stampOf(now)); err != nil {
			return err
		}
		return u.Audit(ctx, p.name, runnerSubject(id), Ev("au.runner_revoked", r.Name))
	})
}

// SetRunnerProject добавляет программу в проект или убирает из него; начатые запуски она доводит.
func SetRunnerProject(ctx context.Context, units UserUnits, p Person, id int64, project string, on bool) error {
	if err := p.check(); err != nil {
		return err
	}
	return units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		r, err := liveRunner(ctx, rt, id)
		if err != nil {
			return err
		}
		if err := rt.SetRunnerProject(ctx, id, project, on); err != nil {
			return err
		}
		if on {
			return u.Audit(ctx, p.name, runnerSubject(id), Ev("au.runner_added", r.Name, project))
		}
		return u.Audit(ctx, p.name, runnerSubject(id), Ev("au.runner_removed", r.Name, project))
	})
}

// ErrRunnerToken — токен программы не годится. Сбой чтения базы — другая ошибка: по отказу программа гасит агентов.
var ErrRunnerToken = errors.New("issue:bad-runner-token")

// RunnerByToken — программа по токену.
func RunnerByToken(ctx context.Context, units UserUnits, repo RunRepo, raw string, now time.Time) (*Runner, error) {
	prefix, secret, ok := splitToken(RunnerTokenScheme, raw)
	if !ok {
		return nil, ErrRunnerToken
	}
	r, hash, found, err := repo.RunnerByPrefix(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if !found || r.RevokedAt != "" || subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(hash)) != 1 {
		return nil, ErrRunnerToken
	}
	if last, err := time.Parse(TimeLayout, r.LastSeenAt); err != nil || now.Sub(last) >= TokenTouchEvery {
		_ = units.Write(ctx, func(u UserUnit) error { return u.RunTx().TouchRunner(ctx, r.ID, stampOf(now)) })
	}
	return r, nil
}
