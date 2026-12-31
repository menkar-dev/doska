package service

import (
	"context"
	"errors"
	"time"

	"github.com/menkar-dev/doska/internal/extdev"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

const trialTime = 3 * time.Second

// Trial asks the rule of the files about a move of an issue that the person sees. The issue is read outside the write
// lock and nothing is stored, counted or sent.
func (s *ExtensionService) Trial(ctx context.Context, in ExtensionTrialIn) (*ExtensionTrialDTO, error) {
	who, files, err := s.editing(ctx, in.Files)
	if err != nil {
		return nil, err
	}
	task, err := s.resolve(ctx, in.Issue)
	if err != nil {
		return nil, err
	}
	move := issue.TrialMove{Task: task, From: in.From, To: in.To, Who: in.Who, New: in.New}
	if move.Who == "" {
		move.Who = issue.PrincipalOf(ctx).Name
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return nil, err
	}
	type result struct {
		trial *extdev.Trial
		err   error
	}
	var r result
	types := s.typeKeys(ctx)
	err = issue.AskTrial(ctx, s.trials, move, func(events []*issue.RuleEvent) (err error) {
		mine := stored[projectExtension{extdev.IDOf(files), events[0].Project()}]
		r, err = onBench(&s.bench, "tests "+who, trialTime, func(context.Context) (r result) {
			r.trial, r.err = extdev.Try(files, events, mine, types...)
			return r
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if errors.Is(r.err, extdev.ErrNoRule) {
		return nil, i18n.Invalid("err.ext.trial_no_rule")
	}
	if r.err != nil {
		p := problemDTO(ctx, extdev.Locate(files, r.err))
		return &ExtensionTrialDTO{Problem: &p}, nil
	}
	t := r.trial
	d := &ExtensionTrialDTO{Answer: t.Answer.Kind, Text: t.Answer.Text, Printed: t.Answer.Printed, MS: millis(t.Took),
		Read: t.Event, Test: t.Test, TestDiffers: t.Differs}
	if t.Broken.Key != "" {
		d.Text = t.Broken.Text(i18n.LangOfCtx(ctx))
	}
	return d, nil
}
