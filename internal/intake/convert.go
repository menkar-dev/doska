package intake

import (
	"strings"
	"time"
)

// Count — значение колонки и сколько раз оно встретилось.
type Count struct {
	Value string
	Count int
}

// Values — различные значения поля в порядке первого появления (для меток — каждая метка отдельно).
func (b *Batch) Values(get func(*Item) []string) []Count {
	at := map[string]int{}
	var out []Count
	for i := range b.Items {
		for _, v := range get(&b.Items[i]) {
			if j, ok := at[v]; ok {
				out[j].Count++
				continue
			}
			at[v] = len(out)
			out = append(out, Count{v, 1})
		}
	}
	return out
}

// DateValues — все значения колонок дат и даты комментариев, какими бы форматом их ни прочитать.
func DateValues(t *Table, mapping []string) []string {
	var out []string
	for col, f := range mapping {
		switch f {
		case FDue, FCreated, FUpdated, FResolved:
			for row := range t.Rows {
				out = append(out, t.Cell(row, col))
			}
		case FComment:
			for row := range t.Rows {
				// Только похожее на дату: один не подошедший под форму комментарий не должен сбивать выбор формата.
				if p := strings.SplitN(t.Cell(row, col), ";", 3); len(p) == 3 && readable(p[0]) {
					out = append(out, p[0])
				}
			}
		}
	}
	return out
}

// readable — читается ли значение хоть одним форматом.
func readable(v string) bool {
	if len(v) > 40 {
		return false
	}
	for _, f := range dateFormats {
		if _, ok := parseWith(v, f.layout, time.UTC); ok {
			return true
		}
	}
	return false
}

func comment(v, format string, loc *time.Location) Comment {
	parts := strings.SplitN(v, ";", 3)
	if len(parts) == 3 && format != "" {
		if at, ok := ParseDate(parts[0], format, loc); ok {
			return Comment{Author: strings.TrimSpace(parts[1]), Text: parts[2], At: &at}
		}
	}
	return Comment{Text: v, Whole: true}
}

// Convert отображает колонки в Batch. format пуст — даты не читаются. text — формат описаний и комментариев.
func Convert(t *Table, mapping []string, format string, loc *time.Location, text string) *Batch {
	b := &Batch{Source: Recognise(t.Header), Items: make([]Item, len(t.Rows)), HasKey: Has(mapping, FKey)}
	for row := range t.Rows {
		it := &b.Items[row]
		it.Row = row + 1
		for col, f := range mapping {
			if f == "" {
				continue
			}
			v := t.Cell(row, col)
			if f != FDesc && f != FComment {
				v = strings.TrimSpace(v)
			}
			if strings.TrimSpace(v) == "" {
				continue
			}
			switch f {
			case FKey:
				it.Key = strings.ToUpper(v)
			case FID:
				it.ID = v
			case FTitle:
				it.Title = v
			case FDesc:
				it.Desc = markdown(v, text)
			case FType:
				it.Type = v
			case FStatus:
				it.Status = v
			case FPriority:
				it.Priority = v
			case FEstimate:
				it.Estimate = v
			case FAssignee:
				it.Assignee = v
			case FReporter:
				it.Reporter = v
			case FLabels:
				it.Labels = append(it.Labels, v)
			case FParent:
				it.Parents = append(it.Parents, strings.ToUpper(v))
			case FComment:
				c := comment(v, format, loc)
				c.Text = markdown(c.Text, text)
				it.Comments = append(it.Comments, c)
			case FLink:
				typ, outward, _ := linkHeader(t.Header[col])
				it.Links = append(it.Links, Link{Type: typ, Outward: outward, Key: strings.ToUpper(v)})
			case FVersion:
				it.Versions = append(it.Versions, v)
			case FSprint:
				it.Sprints = append(it.Sprints, v)
			case FAttach:
				it.Attached = append(it.Attached, attachName(v))
			case FDue, FCreated, FUpdated, FResolved:
				if format == "" {
					continue
				}
				d, ok := ParseDate(v, format, loc)
				if !ok {
					it.BadDates = append(it.BadDates, v)
					continue
				}
				switch f {
				case FDue:
					// Срок — календарная дата, а не момент: пояс значения не сдвигает её.
					it.Due = d.Format("2006-01-02")
				case FCreated:
					it.Created = &d
				case FUpdated:
					it.Updated = &d
				case FResolved:
					it.Resolved = &d
				}
			}
		}
	}
	return b
}

func markdown(v, format string) string {
	if format == TextJira {
		v = FromJira(v)
	}
	return Neutralize(v)
}

// attachName — из «дата;автор;имя;адрес» берётся имя.
func attachName(v string) string {
	if p := strings.SplitN(v, ";", 4); len(p) == 4 {
		return p[2]
	}
	return v
}
