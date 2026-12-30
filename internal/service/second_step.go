package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

var (
	ErrSecondStep   = issue.ErrSecondStep
	ErrNoPending    = issue.ErrNoPending
	ErrBadCode      = issue.ErrBadCode
	ErrPendingSpent = issue.ErrPendingSpent
)

const PendingTTL = issue.PendingTTL

// TOTPCode is here for the adapters' tests.
func TOTPCode(secret []byte, t time.Time) string { return issue.TOTPCode(secret, t) }

// another process on the same database may change the requirement
const requiredTTL = 30 * time.Second

type requiredFlag struct {
	on bool
	at time.Time
}

// SecondStepService is the second step at sign-in. Its own methods act for the signed-in person.
type SecondStepService struct {
	repo     issue.SecondStepRepo
	users    issue.UserRepo
	sessions issue.SessionRepo
	units    issue.UserUnits
	hasher   issue.PasswordHasher
	acl      Access
	now      func() time.Time
	key      string
	allowed  bool
	// whether administrators must have it, kept for requiredTTL
	required atomic.Pointer[requiredFlag]
	writing  sync.Mutex
}

func NewSecondStepService(repo issue.SecondStepRepo, users issue.UserRepo, sessions issue.SessionRepo, units issue.UserUnits,
	hasher issue.PasswordHasher, acl Access, now func() time.Time) *SecondStepService {
	return &SecondStepService{repo: repo, users: users, sessions: sessions, units: units, hasher: hasher, acl: acl, now: now}
}

func (s *Service) SecondStep() *SecondStepService { return s.second }

// UseSecretKey: without a key the second step cannot be turned on.
func (s *SecondStepService) UseSecretKey(key string) { s.key = key }

// Allow offers the second step on this board. Without it nobody can turn it on or be required to, but whoever has it
// is still asked for a code.
func (s *SecondStepService) Allow(on bool) { s.allowed = on }

func (s *SecondStepService) Allowed() bool { return s.allowed }

func (s *SecondStepService) refuseUnlessAllowed() error {
	if !s.allowed {
		return i18n.NotFound("err.second.off")
	}
	return nil
}

func (s *SecondStepService) me(ctx context.Context) (*issue.User, error) {
	p := PrincipalOf(ctx)
	if p == nil || p.UserID == 0 {
		return nil, i18n.Forbidden("err.second.signed_in")
	}
	return issue.LoadUser(ctx, s.users, p.UserID)
}

// the password, so that an unattended browser cannot change how its owner signs in
func (s *SecondStepService) checkPassword(ctx context.Context, password string) (*issue.User, error) {
	u, err := s.me(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := issue.Authenticate(ctx, s.users, s.hasher, u.Username, password); err != nil {
		return nil, i18n.Invalid("err.users.password_wrong")
	}
	return u, nil
}

func (s *SecondStepService) Status(ctx context.Context) (*SecondStepDTO, error) {
	u, err := s.me(ctx)
	if err != nil {
		return nil, err
	}
	out := &SecondStepDTO{HasKey: s.key != "", HasPassword: u.HasPassword}
	if out.On, err = issue.SecondStepOn(ctx, s.repo, u.ID); err != nil {
		return nil, err
	}
	out.Shown = s.allowed || out.On
	if out.CodesLeft, err = s.repo.RecoveryCodesLeft(ctx, u.ID); err != nil {
		return nil, err
	}
	required, err := s.repo.AdminsNeedSecondStep(ctx)
	out.Required = required && issue.GlobalAdmin(u.Role, u.Kind)
	return out, err
}

func (s *SecondStepService) Start(ctx context.Context, password string) (*EnrollmentDTO, error) {
	if err := s.refuseUnlessAllowed(); err != nil {
		return nil, err
	}
	u, err := s.checkPassword(ctx, password)
	if err != nil {
		return nil, err
	}
	e, err := issue.StartSecondStep(ctx, s.units, s.key, u)
	if err != nil {
		return nil, err
	}
	return &EnrollmentDTO{Secret: e.Secret, URI: e.URI}, nil
}

func (s *SecondStepService) Confirm(ctx context.Context, keepSession, code string) ([]string, error) {
	if err := s.refuseUnlessAllowed(); err != nil {
		return nil, err
	}
	u, err := s.me(ctx)
	if err != nil {
		return nil, err
	}
	return issue.ConfirmSecondStep(ctx, s.units, s.key, u, keepSession, code, s.now())
}

func (s *SecondStepService) TurnOff(ctx context.Context, keepSession, password, code string) error {
	u, err := s.checkPassword(ctx, password)
	if err != nil {
		return err
	}
	return issue.TurnOffSecondStep(ctx, s.units, s.key, u, keepSession, code, s.now())
}

func (s *SecondStepService) RenewCodes(ctx context.Context, keepSession, password, code string) ([]string, error) {
	u, err := s.checkPassword(ctx, password)
	if err != nil {
		return nil, err
	}
	return issue.RenewRecoveryCodes(ctx, s.units, s.key, u, keepSession, code, s.now())
}

// Reset is for another person's lost phone.
func (s *SecondStepService) Reset(ctx context.Context, userID int64) error {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return err
	}
	u, err := issue.LoadUser(ctx, s.users, userID)
	if err != nil {
		return err
	}
	return issue.ResetSecondStep(ctx, s.units, u.Username, false)
}

func (s *SecondStepService) ResetOnServer(ctx context.Context, username string) error {
	return issue.ResetSecondStep(ctx, s.units, username, true)
}

// Overview is what the list of users shows.
func (s *SecondStepService) Overview(ctx context.Context) (*SecondStepsDTO, error) {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return nil, err
	}
	steps, err := s.repo.EnabledSecondSteps(ctx)
	if err != nil {
		return nil, err
	}
	out := &SecondStepsDTO{On: map[int64]bool{}}
	for _, x := range steps {
		out.On[x.UserID] = true
	}
	out.KeyMissing, out.KeyChanged = issue.KeyTrouble(s.key, steps)
	out.Required, err = s.repo.AdminsNeedSecondStep(ctx)
	out.Shown = s.allowed || out.Required || len(steps) > 0
	return out, err
}

func (s *SecondStepService) Require(ctx context.Context, on bool) error {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return err
	}
	if on {
		if err := s.refuseUnlessAllowed(); err != nil {
			return err
		}
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if err := issue.RequireSecondStep(ctx, s.units, s.key, on); err != nil {
		return err
	}
	s.required.Store(&requiredFlag{on, s.now()})
	return nil
}

// MustEnroll: this browser session may open nothing but the page where the second step is turned on.
func (s *SecondStepService) MustEnroll(ctx context.Context, u *UserDTO) (bool, error) {
	if !s.allowed {
		return false, nil
	}
	required := s.required.Load()
	if required == nil || s.now().Sub(required.at) > requiredTTL {
		on, err := s.repo.AdminsNeedSecondStep(ctx)
		if err != nil {
			return false, err
		}
		// not over what Require has stored meanwhile
		s.required.CompareAndSwap(required, &requiredFlag{on, s.now()})
		required = s.required.Load()
	}
	if !required.on {
		return false, nil
	}
	return issue.MustEnroll(ctx, s.repo, &issue.User{ID: u.ID, Kind: u.Kind, Role: u.Role, HasPassword: u.HasPassword})
}

// OpenPending follows a right password when a code is still to come.
func (s *SecondStepService) OpenPending(ctx context.Context, userID int64) (string, error) {
	return issue.OpenPending(ctx, s.units, userID, s.now())
}

func (s *SecondStepService) PendingUser(ctx context.Context, pending string) (*UserDTO, bool) {
	u, ok := issue.PendingUser(ctx, s.sessions, s.users, pending, s.now())
	return userDTO(u), ok
}

// Pass takes the code of a pending sign-in and opens the session.
func (s *SecondStepService) Pass(ctx context.Context, pending, code string, expires time.Time) (string, error) {
	return issue.PassSecondStep(ctx, s.units, s.key, pending, code, s.now(), expires)
}
