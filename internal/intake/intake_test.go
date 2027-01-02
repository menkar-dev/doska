package intake

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestReadDelimitersEncodingsQuotes(t *testing.T) {
	for _, d := range Delimiters {
		sep := string(d)
		data := "Summary" + sep + "Labels" + sep + "Labels" + sep + "Description\r\n" +
			"A" + sep + "x" + sep + "y" + sep + "\"one\ntwo " + sep + " \"\"q\"\"\"\r\n\r\n"
		for name, raw := range map[string][]byte{"plain": []byte(data), "bom": append([]byte{0xEF, 0xBB, 0xBF}, data...)} {
			tb, err := Read(raw, ReadOptions{})
			if err != nil {
				t.Fatalf("%q %s: %v", sep, name, err)
			}
			if tb.Delimiter != d || tb.Encoding != EncUTF8 || len(tb.Rows) != 1 || tb.Header[0] != "Summary" {
				t.Fatalf("%q %s: %q %s %v %v", sep, name, tb.Delimiter, tb.Encoding, tb.Header, tb.Rows)
			}
			if want := "one\ntwo " + sep + ` "q"`; tb.Rows[0][3] != want {
				t.Errorf("%q: %q", sep, tb.Rows[0][3])
			}
			b := Convert(tb, Guess(tb.Header), "", time.UTC, TextPlain)
			if !reflect.DeepEqual(b.Items[0].Labels, []string{"x", "y"}) {
				t.Errorf("%q: labels %v", sep, b.Items[0].Labels)
			}
		}
	}
}

func TestRead1251(t *testing.T) {
	// two Russian header and value rows in windows-1251
	raw := []byte("\xd2\xe5\xec\xe0;\xd1\xf2\xe0\xf2\xf3\xf1\r\n\xa8\xe6;\xce\xf2\xea\xf0\xfb\xf2\r\n")
	tb, err := Read(raw, ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if tb.Encoding != Enc1251 || !reflect.DeepEqual(tb.Header, []string{"Тема", "Статус"}) || !reflect.DeepEqual(tb.Rows[0], []string{"Ёж", "Открыт"}) {
		t.Fatalf("%s %q %q", tb.Encoding, tb.Header, tb.Rows)
	}
	if g := Guess(tb.Header); !reflect.DeepEqual(g, []string{FTitle, FStatus}) {
		t.Fatal(g)
	}
}

func TestReadRefusals(t *testing.T) {
	long := "Summary\n" + strings.Repeat("x\n", MaxItems+1)
	for name, c := range map[string]struct {
		data string
		key  string
	}{
		"empty":   {"", "empty"},
		"header":  {"Summary\n", "no issues"},
		"rows":    {long, "10000"},
		"size":    {"Summary\n" + strings.Repeat("a", MaxBytes), "20 MB"},
		"cell":    {"Summary\n" + strings.Repeat("a", MaxCell+1), "1024 KB"},
		"columns": {strings.Repeat(",", MaxColumns+1) + "x\n", "1000 columns"},
		"nul":     {"Summary\n\x00\n", "not a text"},
		"quote":   {"Summary\n\"abc\n", "quotes"},
		"utf16":   {"\xff\xfeS\x00", "UTF-16"},
	} {
		_, err := Read([]byte(c.data), ReadOptions{})
		if err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Read([]byte("Summary\n"+strings.Repeat("x\n", MaxItems)), ReadOptions{}); err != nil {
		t.Errorf("ровно %d задач: %v", MaxItems, err)
	}
}

func TestRecogniseAndGuess(t *testing.T) {
	jira := []string{"Summary", "Issue key", "Issue id", "Parent id", "Issue Type", "Status", "Labels", "Labels", "Custom field (Story Points)", "Custom field (Epic Link)", "Comment"}
	if Recognise(jira) != SourceJira {
		t.Fatal("jira")
	}
	want := []string{FTitle, FKey, FID, FParent, FType, FStatus, FLabels, FLabels, FEstimate, FParent, FComment}
	if got := Guess(jira); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	unknown := []string{"Alpha", "Beta"}
	if Recognise(unknown) != SourceCSV || Has(Guess(unknown), FTitle) {
		t.Fatal("неизвестный CSV")
	}
	got := NormMapping([]string{"a", "b", "c"}, []string{FTitle, FTitle, "nonsense"})
	if !reflect.DeepEqual(got, []string{FTitle, "", ""}) {
		t.Fatal(got)
	}
}

func TestSuggestDates(t *testing.T) {
	cases := []struct {
		values []string
		format string
		n      int
	}{
		{[]string{"25/Dec/26 05:36", "03/Feb/26"}, "dd/MMM/yy", 1},
		{[]string{"25/Dec/26 5:36 PM"}, "dd/MMM/yy", 1},
		{[]string{"25/дек/26 05:36"}, "dd/MMM/yy", 1},
		{[]string{"03/04/26"}, "", 2},
		{[]string{"03/04/26", "13/04/26"}, "dd/MM/yy", 1},
		{[]string{"03/04/26", "04/13/26"}, "MM/dd/yy", 1},
		{[]string{"03/04/2026 10:00", "25/04/2026 10:00"}, "dd/MM/yyyy", 1},
		{[]string{"2026-12-25T10:00:00.000+0300", "2026-01-02 10:00:00"}, "yyyy-MM-dd", 1},
		{[]string{"25.12.2026"}, "dd.MM.yyyy", 1},
		{[]string{"Dec 25, 2026, 5:36 PM"}, "MMM dd, yyyy", 1},
		{[]string{"tomorrow"}, "", 0},
		{[]string{"", " "}, "", 0},
	}
	for _, c := range cases {
		g := SuggestDates(c.values)
		if g.Format != c.format || len(g.Candidates) != c.n {
			t.Errorf("%q: %+v", c.values, g)
		}
	}
}

func TestParseDateZone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		t.Fatal(err)
	}
	d, ok := ParseDate("03/Feb/26 05:00", "dd/MMM/yy", loc)
	if !ok || d.UTC().Format(time.RFC3339) != "2026-02-03T00:00:00Z" {
		t.Fatal(d.UTC(), ok)
	}
	d, ok = ParseDate("2026-02-03T05:00:00Z", "yyyy-MM-dd", loc)
	if !ok || d.UTC().Hour() != 5 {
		t.Fatal("пояс значения сильнее выбранного", d, ok)
	}
}

func TestSuggestions(t *testing.T) {
	for v, want := range map[string]string{"Highest": "P0", "Blocker": "P0", "High": "P1", "Critical": "P1", "Medium": "P2",
		"Major": "P2", "Low": "P3", "Lowest": "P3", "Minor": "P3", "Trivial": "P3", "Urgent": "P2"} {
		p, known := Priority(v)
		if p != want || known != (v != "Urgent") {
			t.Errorf("%s: %s %v", v, p, known)
		}
	}
	scale := []int{1, 2, 3, 5, 8, 13}
	for v, want := range map[string]string{"1": "1", "4": "5", "4.0": "5", "0,5": "1", "13": "13", "20": "", "0": "", "-1": "", "x": ""} {
		if got := Estimate(v, scale); got != want {
			t.Errorf("%s: %q", v, got)
		}
	}
	for v, want := range map[string]string{"Sub-task": "subtask", "Initiative": "epic", "Bug": "bug", "Whatever": "task"} {
		if Type(v) != want {
			t.Error(v, Type(v))
		}
	}
}
