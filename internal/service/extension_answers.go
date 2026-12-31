package service

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

const (
	answersKept  = 50 // of each extension
	answersDelay = 500 * time.Millisecond
	answersTime  = 5 * time.Second
)

// answerLog gathers what the rules answered and writes it after the changes, never inside or before one. What cannot
// be written is dropped: the list is for looking at, not a record.
type answerLog struct {
	repo  issue.ExtensionAnswers
	stamp func() string

	mu      sync.Mutex
	waiting map[string][]issue.ExtensionAnswer // the latest of each, oldest first
	planned bool

	writing sync.Mutex
}

// add is called after every write of the board, so it only keeps the list.
func (l *answerLog) add(list []issue.ExtensionAnswer) {
	at := l.stamp()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.waiting == nil {
		l.waiting = map[string][]issue.ExtensionAnswer{}
	}
	for _, a := range list {
		a.At = at
		of := append(l.waiting[a.Extension], a)
		if len(of) > answersKept {
			of = of[1:]
		}
		l.waiting[a.Extension] = of
	}
	if !l.planned {
		l.planned = true
		time.AfterFunc(answersDelay, func() { l.flush(context.Background()) })
	}
}

func (l *answerLog) flush(ctx context.Context) {
	l.writing.Lock()
	defer l.writing.Unlock()
	l.mu.Lock()
	var list []issue.ExtensionAnswer
	for _, of := range l.waiting {
		list = append(list, of...)
	}
	l.waiting, l.planned = nil, false
	l.mu.Unlock()
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answersTime)
	defer cancel()
	if err := l.repo.AddExtensionAnswers(ctx, list, answersKept); err != nil {
		log.Printf("answers of extensions: %v", err)
	}
}

// FlushAnswers writes what is still in memory; for the end of the process.
func (s *ExtensionService) FlushAnswers(ctx context.Context) { s.answers.flush(ctx) }

// latest answers of one extension; of an issue in a project out of sight only that there was one.
func (s *ExtensionService) latest(ctx context.Context, id string) ([]ExtensionAnswerDTO, error) {
	s.answers.flush(ctx)
	rows, err := s.answers.repo.LatestExtensionAnswers(ctx, id, answersKept)
	if err != nil {
		return nil, err
	}
	out := []ExtensionAnswerDTO{}
	for _, a := range rows {
		d := ExtensionAnswerDTO{At: a.At, Answer: a.Kind, MS: millis(a.Took)}
		if a.Task == 0 || a.Key != "" {
			d.Who, d.Issue, d.From, d.To, d.FromLabel, d.ToLabel = a.Who, a.Key, a.From, a.To, a.FromLabel, a.ToLabel
		}
		out = append(out, d)
	}
	return out, nil
}

// millis with two digits after the point
func millis(d time.Duration) float64 {
	return float64(d.Round(10*time.Microsecond).Microseconds()) / 1000
}
