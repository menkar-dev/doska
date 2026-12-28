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

// DateValues — все значения колонок дат.
func DateValues(t *Table, mapping []string) []string {
	var out []string
	for col, f := range mapping {
		if f != FDue && f != FCreated && f != FUpdated && f != FResolved {
			continue
		}
		for row := range t.Rows {
			out = append(out, t.Cell(row, col))
		}
	}
	return out
}

// Convert отображает колонки в Batch. format пуст — даты не читаются.
func Convert(t *Table, mapping []string, format string, loc *time.Location) *Batch {
	b := &Batch{Source: Recognise(t.Header), Items: make([]Item, len(t.Rows)), HasKey: Has(mapping, FKey)}
	for row := range t.Rows {
		it := &b.Items[row]
		it.Row = row + 1
		for col, f := range mapping {
			if f == "" {
				continue
			}
			v := t.Cell(row, col)
			if f != FDesc {
				v = strings.TrimSpace(v)
			}
			if v == "" {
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
				it.Desc = v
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
