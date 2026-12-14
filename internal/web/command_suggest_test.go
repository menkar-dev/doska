package web

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/store"
)

// cs — подсказка команды, где «|» — курсор.
func cs(t *testing.T, s *store.Store, q string) *jql.Suggestion {
	t.Helper()
	rs := []rune(q)
	pos := -1
	for i, r := range rs {
		if r == '|' {
			pos = i
			rs = append(rs[:i], rs[i+1:]...)
			break
		}
	}
	res, err := suggester(s).CommandSuggest(context.Background(), string(rs), pos)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return res
}

func TestSuggestCommandWords(t *testing.T) {
	s, _ := jqlStore(t)
	r := cs(t, s, "|")
	wantTexts(t, "", r, "word", "state", "sprint", "tag", "untag", "estimate", "parent")
	if len(r.Items) != len(jql.CmdWords) || r.Items[0].Insert != "state " {
		t.Errorf("слова: %v", texts(r))
	}
	// Префикс слова под курсором: заменяется слово целиком.
	r = cs(t, s, "sp|")
	wantTexts(t, "sp", r, "word", "sprint")
	if it := find(r, "sprint"); it.From != 0 || it.To != 2 || find(r, "state") != nil {
		t.Errorf("sp: %+v %v", it, texts(r))
	}
	// После законченной пары — снова слова; перед ними вставка получает пробел.
	r = cs(t, s, "state done |")
	wantTexts(t, "state done |", r, "word", "tag", "priority")
	r = cs(t, s, "state done pr|")
	wantTexts(t, "state done pr|", r, "word", "priority")
	if it := find(r, "priority"); it.From != 11 || it.To != 13 {
		t.Errorf("pr: %+v", it)
	}
	// Чужое слово — подсказывать нечего.
	if r = cs(t, s, "foo |"); r.Context != "none" || len(r.Items) != 0 {
		t.Errorf("foo: %+v", r)
	}
}

func TestSuggestCommandValues(t *testing.T) {
	s, _ := jqlStore(t)
	r := cs(t, s, "state |")
	wantTexts(t, "state |", r, "value", "In Progress", "Done")
	if r.Field != "state" || find(r, "Done").Category != "done" || find(r, "Done").Count == nil || *find(r, "Done").Count != 1 {
		t.Errorf("state: %+v", find(r, "Done"))
	}
	// Значение из нескольких слов подсказывается целиком, и заменяется всё набранное.
	r = cs(t, s, "state in pr|")
	wantTexts(t, "state in pr|", r, "value", "In Progress")
	if it := find(r, "In Progress"); it.From != 6 || it.To != 11 {
		t.Errorf("in pr: %+v", it)
	}
	r = cs(t, s, "state in |")
	wantTexts(t, "state in |", r, "value", "In Progress")
	// Значение сразу после слова без пробела — слово.
	wantTexts(t, "state|", cs(t, s, "state|"), "word", "state")

	wantTexts(t, "sprint", cs(t, s, "sprint |"), "value", "current", "next", "backlog", "Спринт 1")
	wantTexts(t, "version", cs(t, s, "version |"), "value", "none", "1.0")
	wantTexts(t, "priority", cs(t, s, "priority |"), "value", "P0", "P3")
	wantTexts(t, "for", cs(t, s, "for |"), "value", "me", "claude-a", "владелец")
	wantTexts(t, "assignee", cs(t, s, "assignee |"), "value", "me", "none")
	wantTexts(t, "tag", cs(t, s, "tag |"), "value", "ui", "api")
	wantTexts(t, "type", cs(t, s, "type |"), "value", "bug", "epic")
	wantTexts(t, "estimate", cs(t, s, "estimate |"), "value", "3", "13")
	// Курсор в середине: подсказка по слову под ним, хвост не трогается.
	r = cs(t, s, "sprint ne| state done")
	wantTexts(t, "sprint ne|", r, "value", "next")
	if it := find(r, "next"); it.From != 7 || it.To != 9 || strings.HasSuffix(it.Insert, " ") {
		t.Errorf("середина: %+v", it)
	}
	// Ошибка разбора всей команды приходит с позицией (с единицы).
	r = cs(t, s, "state nowhere|")
	if r.Error == nil || r.Error.Pos != 7 {
		t.Errorf("error: %+v", r.Error)
	}
	if r = cs(t, s, "state done|"); r.Error != nil {
		t.Errorf("корректная команда с ошибкой: %+v", r.Error)
	}
}

func TestSuggestCommandNewLabelOnlyExplicit(t *testing.T) {
	s, _ := jqlStore(t)
	// Существующая метка — без пункта «создать».
	for _, it := range cs(t, s, "tag ui|").Items {
		if it.Kind == "create" {
			t.Errorf("создание для существующей: %+v", it)
		}
	}
	r := cs(t, s, "tag u|")
	last := r.Items[len(r.Items)-1]
	if last.Kind != "create" || last.Text != "+ create label «u»" || last.Insert != "u " || last.From != 4 || last.To != 5 {
		t.Fatalf("пункт создания: %+v (%v)", last, texts(r))
	}
	if find(r, "ui") == nil {
		t.Errorf("существующие потерялись: %v", texts(r))
	}
	// Единственный источник создания — этот пункт: набранное само не превращается в Items со значением «u».
	for _, it := range r.Items[:len(r.Items)-1] {
		if it.Text == "u" {
			t.Errorf("новая метка среди обычных: %+v", it)
		}
	}
	// Пустой префикс, untag и другие слова — без создания.
	for _, q := range []string{"tag |", "untag zz|", "state zz|"} {
		for _, it := range cs(t, s, q).Items {
			if it.Kind == "create" {
				t.Errorf("%q: %+v", q, it)
			}
		}
	}
	// Потолок выдачи держится и с пунктом создания.
	for i := 0; i < 30; i++ {
		store.Must(t, store.ErrOnly(s.CreateLabel(context.Background(), store.LabelInput{Key: "lbl" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Author: "test"})))
	}
	r = cs(t, s, "tag l|")
	if len(r.Items) != jql.SuggestMax || r.Items[len(r.Items)-1].Kind != "create" {
		t.Errorf("потолок: %d %v", len(r.Items), texts(r))
	}
}

func TestSuggestCommandAPI(t *testing.T) {
	srv, _, _ := bulkServer(t)
	out := call(t, srv, "GET", "/api/command/suggest?q="+url.QueryEscape("sprint ne")+"&pos=9", nil, 200)
	var r jql.Suggestion
	json.Unmarshal(out, &r)
	if r.Context != "value" || r.Field != "sprint" || find(&r, "next") == nil {
		t.Fatalf("REST: %s", out)
	}
	call(t, srv, "GET", "/api/command/suggest?q=state&pos=-1", nil, 400)
	call(t, srv, "GET", "/api/command/suggest?q=state&pos=x", nil, 400)
	out = call(t, srv, "GET", "/api/command/suggest", nil, 200) // без q — слова
	json.Unmarshal(out, &r)
	if r.Context != "word" {
		t.Fatalf("пустой запрос: %s", out)
	}
	call(t, srv, "GET", "/api/command/suggest?q="+strings.Repeat("a", jql.CmdMax+1), nil, 400)
}
