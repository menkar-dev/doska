package service

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Роадмап эпиков: полоса на эпик от начала до срока. Начало: своё start_date → самое раннее начало подзадач → дата
// создания; конец: свой срок → самый поздний срок подзадач → дата выпуска версии. StartFrom/EndFrom говорят, откуда
// взята дата.

const roadmapRow = 34

// Roadmap — эпики проекта на шкале времени. closed — показывать и закрытые (по умолчанию только открытые и закрытые
// за последние 30 дней).
func (s *ReportService) Roadmap(ctx context.Context, project string, closed bool) (*RoadmapDTO, error) {
	if _, err := s.projects.Get(ctx, project); err != nil {
		return nil, err
	}
	epics, err := s.tasks.List(ctx, store.Filter{Project: project, Type: []string{"epic"}, IncludeArchived: true, ArchivedProject: true})
	if err != nil {
		return nil, err
	}
	now := s.now()
	today := now.In(time.Local).Format(store.DateLayout)
	cutoff := now.AddDate(0, 0, -30).UTC().Format(store.TimeLayout)
	rm := &RoadmapDTO{Project: project, Today: today, Items: []*RoadmapItemDTO{}}
	ids := []int64{}
	byID := map[int64]*RoadmapItemDTO{}
	for _, e := range epics {
		if e.Category == "cancelled" || (!closed && e.Category == "done" && e.DoneAt < cutoff) {
			continue
		}
		it := &RoadmapItemDTO{Epic: e}
		rm.Items = append(rm.Items, it)
		ids = append(ids, e.ID)
		byID[e.ID] = it
	}
	totals, err := s.repo.EpicTotals(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, c := range totals {
		it := byID[c.Epic]
		it.Children, it.Done, it.Points, it.DonePoints = c.Children, c.Done, c.Points, c.DonePoints
		if it.Epic.Start == "" && c.MinStart != nil {
			it.Start, it.StartFrom = *c.MinStart, "subtasks"
		}
		if it.Epic.Due == "" && c.MaxDue != nil {
			it.End, it.EndFrom = *c.MaxDue, "subtasks"
		}
	}
	releases := map[int64]string{}
	if vs, err := s.versions.List(ctx, project, true); err == nil {
		for _, v := range vs {
			releases[v.ID] = v.ReleaseDate
		}
	}
	for _, it := range rm.Items {
		e := it.Epic
		switch {
		case e.Start != "":
			it.Start, it.StartFrom = e.Start, "start_date"
		case it.Start == "":
			it.Start, it.StartFrom = localDate(e.CreatedAt), "created"
		}
		switch {
		case e.Due != "":
			it.End, it.EndFrom = e.Due, "due"
		case it.End != "":
		case e.FixVersionID != nil && releases[*e.FixVersionID] != "":
			it.End, it.EndFrom = releases[*e.FixVersionID], "version"
		default:
			it.EndFrom = "none"
		}
		if it.End != "" && it.End < it.Start { // выведенные даты могут разойтись
			it.Start = it.End
		}
		it.Overdue = it.End != "" && it.End < today && !workflow.IsClosed(e.Category)
		if it.Children > 0 {
			it.Pct = 100 * float64(it.Done) / float64(it.Children)
		} else if e.Category == "done" {
			it.Pct = 100
		}
	}
	layoutRoadmap(rm)
	return rm, nil
}

// localDate — дата метки времени в часовом поясе сервиса.
func localDate(stamp string) string {
	t, err := time.Parse(store.TimeLayout, stamp)
	if err != nil {
		if len(stamp) >= 10 {
			return stamp[:10]
		}
		return stamp
	}
	return t.In(time.Local).Format(store.DateLayout)
}

// layoutRoadmap — шкала: от самого раннего начала до самого позднего конца (и сегодня), с полями по неделе; деления —
// по месяцам.
func layoutRoadmap(rm *RoadmapDTO) {
	day := func(s string) time.Time { t, _ := time.Parse(store.DateLayout, s); return t }
	today := day(rm.Today)
	from, to := today, today
	for _, it := range rm.Items {
		if st := day(it.Start); st.Before(from) {
			from = st
		}
		end := it.End
		if end == "" {
			it.Open = true
			e := day(it.Start).AddDate(0, 0, 14)
			if e.Before(today) {
				e = today
			}
			end = e.Format(store.DateLayout)
		}
		if e := day(end); e.After(to) {
			to = e
		}
	}
	from, to = from.AddDate(0, 0, -7), to.AddDate(0, 0, 7)
	rm.From, rm.To = from.Format(store.DateLayout), to.Format(store.DateLayout)
	span := to.Sub(from).Hours() / 24
	pos := func(t time.Time) float64 { return 100 * t.Sub(from).Hours() / 24 / span }
	for i, it := range rm.Items {
		st := day(it.Start)
		end := today
		switch {
		case it.End != "":
			end = day(it.End)
		case st.AddDate(0, 0, 14).After(today):
			end = st.AddDate(0, 0, 14)
		}
		it.X = pos(st)
		it.W = pos(end.AddDate(0, 0, 1)) - it.X // срок — включительно
		if it.W < 0.6 {
			it.W = 0.6
		}
		it.DoneW = it.W * it.Pct / 100
		it.Y = 28 + i*roadmapRow
		it.TextY = it.Y + 16
	}
	months := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	m := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)
	if m.Before(from) {
		m = m.AddDate(0, 1, 0)
	}
	if span <= 70 { // короткая шкала — деления по понедельникам
		w := from.AddDate(0, 0, (8-int(from.Weekday()))%7)
		for ; w.Before(to); w = w.AddDate(0, 0, 7) {
			rm.Ticks = append(rm.Ticks, RoadmapTickDTO{X: pos(w), Label: w.Format("02.01"), Week: true, At: w})
		}
	} else {
		step := 1
		if span > 400 {
			step = 3
		}
		for ; m.Before(to); m = m.AddDate(0, step, 0) {
			label := months[m.Month()-1]
			if m.Month() == time.January || len(rm.Ticks) == 0 {
				label += " " + m.Format("2006")
			}
			rm.Ticks = append(rm.Ticks, RoadmapTickDTO{X: pos(m), Label: label, At: m, ShowYear: m.Month() == time.January || len(rm.Ticks) == 0})
		}
	}
	rm.TodayX = pos(today)
	rm.Height = 28 + len(rm.Items)*roadmapRow + 8
}
