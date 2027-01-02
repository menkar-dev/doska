package intake

import (
	"regexp"
	"strings"
	"time"
)

type dateFormat struct {
	name, layout string
	// offered only when no primary format fits
	fallback bool
}

var dateFormats = []dateFormat{
	{name: "dd/MMM/yy", layout: "2/Jan/06"},
	{name: "dd/MMM/yyyy", layout: "2/Jan/2006"},
	{name: "dd-MMM-yy", layout: "2-Jan-06"},
	{name: "dd-MMM-yyyy", layout: "2-Jan-2006"},
	{name: "dd MMM yyyy", layout: "2 Jan 2006"},
	{name: "MMM dd, yyyy", layout: "Jan 2, 2006"},
	{name: "yyyy-MM-dd", layout: "2006-1-2"},
	{name: "yyyy/MM/dd", layout: "2006/1/2"},
	{name: "dd.MM.yyyy", layout: "2.1.2006"},
	{name: "dd.MM.yy", layout: "2.1.06"},
	{name: "dd/MM/yyyy", layout: "2/1/2006"},
	{name: "MM/dd/yyyy", layout: "1/2/2006"},
	{name: "dd/MM/yy", layout: "2/1/06"},
	{name: "MM/dd/yy", layout: "1/2/06"},
	{name: "yy/MM/dd", layout: "06/1/2", fallback: true},
}

func DateFormats() []string {
	out := make([]string, len(dateFormats))
	for i, f := range dateFormats {
		out[i] = f.name
	}
	return out
}

var reTime = regexp.MustCompile(`^(.*?)(?:[ T]+(\d{1,2}:\d{2}(?::\d{2}(?:\.\d+)?)?)\s*([AaPp][Mm])?\s*(Z|[+-]\d{2}:?\d{2})?)?$`)

var ruMonths = strings.NewReplacer("янв", "Jan", "фев", "Feb", "мар", "Mar", "апр", "Apr", "мая", "May", "май", "May",
	"июн", "Jun", "июл", "Jul", "авг", "Aug", "сен", "Sep", "окт", "Oct", "ноя", "Nov", "дек", "Dec")

// loc applies when the value has no zone
func ParseDate(value, name string, loc *time.Location) (time.Time, bool) {
	for _, f := range dateFormats {
		if f.name == name {
			return parseWith(value, f.layout, loc)
		}
	}
	return time.Time{}, false
}

func parseWith(value, layout string, loc *time.Location) (time.Time, bool) {
	m := reTime.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return time.Time{}, false
	}
	date := ruMonths.Replace(strings.TrimSuffix(strings.TrimSpace(m[1]), ","))
	clock, ampm, zone := m[2], strings.ToUpper(m[3]), m[4]
	if clock != "" {
		format := "15:04"
		if ampm != "" {
			format = "3:04"
		}
		if strings.Count(clock, ":") == 2 {
			format += ":05"
		}
		if ampm != "" {
			format, clock = format+" PM", clock+" "+ampm
		}
		layout, date = layout+" "+format, date+" "+clock
	}
	if zone != "" {
		zl := "Z07:00"
		if zone != "Z" && !strings.Contains(zone, ":") {
			zl = "Z0700"
		}
		layout, date = layout+zl, date+zone
	}
	t, err := time.ParseInLocation(layout, date, loc)
	if err != nil || t.Year() < 1970 || t.Year() > 2200 {
		return time.Time{}, false
	}
	return t, true
}

type DateGuess struct {
	// empty when a person has to choose, or there are no dates
	Format     string
	Candidates []string
	Total      int
}

// no choice when both day-month and month-day fit
func SuggestDates(values []string) DateGuess {
	var g DateGuess
	var seen []string
	uniq := map[string]bool{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		g.Total++
		if !uniq[v] {
			uniq[v] = true
			seen = append(seen, v)
		}
	}
	if g.Total == 0 {
		return g
	}
	for _, fallback := range []bool{false, true} {
		for _, f := range dateFormats {
			if f.fallback != fallback {
				continue
			}
			ok := true
			for _, v := range seen {
				if _, ok = parseWith(v, f.layout, time.UTC); !ok {
					break
				}
			}
			if ok {
				g.Candidates = append(g.Candidates, f.name)
			}
		}
		if len(g.Candidates) > 0 {
			break
		}
	}
	if len(g.Candidates) == 1 {
		g.Format = g.Candidates[0]
	}
	return g
}
