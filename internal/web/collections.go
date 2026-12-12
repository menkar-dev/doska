package web

import (
	"net/http"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/store"
)

// Постраничные ответы коллекций REST; правила — page.go и README («Коллекции и пагинация»).

// sortSet — разрешённые sort ресурса (первый — по умолчанию) и ключи упорядочивания каждого.
// nil у имени — порядок источника (хранилища или JQL ORDER BY), курсор тогда позиционный.
type sortSet[T any] struct {
	names []string
	keys  map[string]func(T) []string
}

func newSorts[T any](def string, defKeys func(T) []string) *sortSet[T] {
	return &sortSet[T]{names: []string{def}, keys: map[string]func(T) []string{def: defKeys}}
}

func (s *sortSet[T]) add(name string, keys func(T) []string) *sortSet[T] {
	s.names = append(s.names, name)
	s.keys[name] = keys
	return s
}

func (s *sortSet[T]) spec() pageSpec { return stdPaging(s.names...) }

// queryKey — путь и параметры выборки без постраничности и проекции: по ним курсор
// привязан к запросу.
func queryKey(r *http.Request, skip ...string) string {
	q := r.URL.Query()
	for _, k := range append([]string{"limit", "cursor", "sort", "fields", "max_text", "lang"}, skip...) {
		q.Del(k)
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(canonAPIPath(r.URL.Path))
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		b.WriteString("\x00" + k + "=" + strings.Join(vs, ","))
	}
	return b.String()
}

// listPage — общий путь справочников и списков, отдаваемых хранилищем целиком:
// разбор параметров до чтения, затем срез по курсору и конверт. wrap добавляет в ответ
// соседние ключи (unread, counts); nil — чистый конверт.
func listPage[T any](w http.ResponseWriter, r *http.Request, ss *sortSet[T], id func(T) string, load func() ([]T, error), wrap func(pageOf) any) {
	pr, err := parsePage(r.URL.Query(), ss.spec(), queryKey(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	items, err := load()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	_, env, err := paginate(pr, items, id, ss.keys[pr.Sort])
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if wrap != nil {
		writeJSON(w, 200, wrap(env))
		return
	}
	writeJSON(w, 200, env)
}

// Ключи сортировки по типам ресурсов.

func taskSorts() *sortSet[*store.Task] {
	pri := func(t *store.Task) []string { return []string{kn(int64(t.Priority)), ksd(t.UpdatedAt)} }
	score := func(desc bool) func(*store.Task) []string {
		return func(t *store.Task) []string {
			if t.Score == nil {
				return []string{"1", ""}
			}
			n := int64(*t.Score*100 + 0.5)
			if desc {
				return []string{"0", knd(n)}
			}
			return []string{"0", kn(n)}
		}
	}
	due := func(desc bool) func(*store.Task) []string {
		return func(t *store.Task) []string {
			switch {
			case t.Due == "":
				return []string{"1", ""}
			case desc:
				return []string{"0", ksd(t.Due)}
			}
			return []string{"0", t.Due}
		}
	}
	return newSorts("priority", pri).
		add("rank", func(t *store.Task) []string { return []string{t.Rank} }).
		add("-updated", func(t *store.Task) []string { return []string{ksd(t.UpdatedAt)} }).
		add("updated", func(t *store.Task) []string { return []string{t.UpdatedAt} }).
		add("-created", func(t *store.Task) []string { return []string{knd(t.ID)} }).
		add("created", func(t *store.Task) []string { return []string{kn(t.ID)} }).
		add("due", due(false)).add("-due", due(true)).
		add("-score", score(true)).add("score", score(false)).
		add("jql", nil)
}
