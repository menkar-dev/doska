package issue

import (
	"context"
	"time"
)

type SecondStep struct {
	UserID int64
	// sealed
	Secret string
	// false: shown but not yet confirmed by a code
	Enabled  bool
	LastStep int64
	// no six-digit code is taken before this moment
	PausedUntil time.Time
}

type SecondStepRepo interface {
	SecondStepOf(ctx context.Context, userID int64) (s SecondStep, found bool, err error)
	RecoveryCodesLeft(ctx context.Context, userID int64) (int, error)
	// those that are on
	EnabledSecondSteps(ctx context.Context) ([]SecondStep, error)
	AdminsNeedSecondStep(ctx context.Context) (bool, error)
}

// Every write reports whether it applied, so two requests cannot use one thing.
type SecondStepTx interface {
	SecondStepRepo
	// locks the row until the transaction ends, so attempts on one account take turns
	LockSecondStep(ctx context.Context, userID int64) (SecondStep, bool, error)
	// returns how many wrong codes in a row
	CountWrongCode(ctx context.Context, userID int64) (int, error)
	PauseCodes(ctx context.Context, userID int64, until time.Time) error
	ForgetWrongCodes(ctx context.Context, userID int64) error
	// false: it is already on
	PutPendingSecret(ctx context.Context, userID int64, sealed string) (bool, error)
	// false: the pending secret has changed
	EnableSecondStep(ctx context.Context, userID int64, sealed string, step int64) (bool, error)
	// false: this step or a later one is used
	UseStep(ctx context.Context, userID, step int64) (bool, error)
	UseRecoveryCode(ctx context.Context, userID int64, hash string) (bool, error)
	ReplaceRecoveryCodes(ctx context.Context, userID int64, hashes []string) error
	// false: there was none
	DropSecondStep(ctx context.Context, userID int64) (bool, error)
	SetAdminsNeedSecondStep(ctx context.Context, on bool) error
}
