package issue

// Связи и комментарии плана импорта.

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/intake"
)

// Виды связей в task_links, которые восстанавливает импорт.
const (
	linkRelates    = "relates_to"
	linkDuplicates = "duplicates"
)

// LinkSkip — решение «не переносить» для прочих типов связей; иначе они становятся «relates to».
const LinkSkip = "skip"

// linkWalkBudget — сколько шагов по графу тратится на поиск циклов: враждебный файл не должен стоить квадрата.
const linkWalkBudget = 2_000_000

// LinkKind — вид связи по названию типа Jira; пусто — прочий.
func LinkKind(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "blocks", "blocker":
		return LinkBlocks
	case "duplicate", "duplicates":
		return linkDuplicates
	case "relates", "relates to", "relate":
		return linkRelates
	}
	return ""
}

// ImportEnd — конец связи: запись этого файла (Row ≥ 0) или задача прошлого импорта (Task).
type ImportEnd struct {
	Row  int
	Task int64
}

func (e ImportEnd) node() int64 {
	if e.Row >= 0 {
		return -int64(e.Row) - 1
	}
	return e.Task
}

// ImportEdge — связь плана в каноническом направлении.
type ImportEdge struct {
	Kind     string
	Src, Dst ImportEnd
}

// planLinks восстанавливает связи: хотя бы один конец — создаваемая задача, связь с обеих сторон — одна.
func planLinks(p *ImportPlan, f ImportFacts, b *intake.Batch, spec ImportSpec) {
	at := map[string]int{}
	for i := range p.Issues {
		if out := &p.Issues[i]; !out.Failed && out.OrigKey != "" {
			at[out.OrigKey] = i
		}
	}
	earlier := map[string]int64{}
	for _, r := range f.Imported {
		if r.Project == f.Target.Key && r.Key != "" {
			earlier[r.Key] = r.Task
		}
	}
	// end — задача с этим ключом: из файла или прошлого импорта в этот проект.
	end := func(key string) (ImportEnd, bool) {
		if j, ok := at[key]; ok {
			switch out := &p.Issues[j]; {
			case !out.Skip:
				return ImportEnd{Row: j}, true
			case !out.Moved:
				return ImportEnd{Row: -1, Task: out.Existing}, true
			}
			return ImportEnd{}, false
		}
		task, ok := earlier[key]
		return ImportEnd{Row: -1, Task: task}, ok
	}

	type id struct {
		kind     string
		src, dst int64
	}
	seen := map[id]bool{}
	type listed struct {
		edge ImportEdge
		note ImportNote
	}
	var blocks []listed
	for i := range p.Issues {
		out := &p.Issues[i]
		if out.Failed {
			continue
		}
		self := ImportEnd{Row: i}
		if out.Skip {
			if out.Moved {
				continue
			}
			self = ImportEnd{Row: -1, Task: out.Existing}
		}
		for _, l := range b.Items[i].Links {
			note := func(kind string) ImportNote {
				return ImportNote{kind, out.Row, out.OrigKey, l.Type + " " + l.Key}
			}
			other, ok := end(l.Key)
			if self.Row < 0 && (!ok || other.Row < 0) {
				continue // обе стороны уже на доске или связывать не с чем: пропущенным связей не добавляется
			}
			kind := LinkKind(l.Type)
			if kind == "" {
				if spec.LinkTypes[l.Type] == LinkSkip {
					p.Notes = append(p.Notes, note(ImpLinkSkipped))
					continue
				}
				kind = linkRelates
			}
			switch {
			case !ok:
				p.Notes = append(p.Notes, note(ImpLinkMissing))
				continue
			case other == self:
				p.Notes = append(p.Notes, note(ImpLinkSelf))
				continue
			}
			src, dst := self, other
			if !l.Outward {
				src, dst = other, self
			}
			key := id{kind, src.node(), dst.node()}
			if kind == linkRelates && key.src > key.dst {
				key.src, key.dst = key.dst, key.src
			}
			if seen[key] {
				continue
			}
			if kind == linkDuplicates && seen[id{kind, key.dst, key.src}] {
				p.Notes = append(p.Notes, note(ImpLinkMutual))
				continue
			}
			seen[key] = true
			if kind == LinkBlocks {
				blocks = append(blocks, listed{ImportEdge{kind, src, dst}, note(ImpLinkCycle)})
				continue
			}
			p.Links = append(p.Links, ImportEdge{kind, src, dst})
		}
	}
	defer noteEarlier(p, f)
	if len(blocks) == 0 {
		return
	}

	// Цикл может замкнуть только ребро внутри одной компоненты сильной связности общего графа.
	all := map[int64][]int64{}
	adj := map[int64][]int64{}
	for _, e := range f.Blocks {
		all[e.Src] = append(all[e.Src], e.Dst)
		adj[e.Src] = append(adj[e.Src], e.Dst)
	}
	nodes := make([]int64, 0, len(blocks))
	for _, x := range blocks {
		s, d := x.edge.Src.node(), x.edge.Dst.node()
		all[s] = append(all[s], d)
		nodes = append(nodes, s)
	}
	comp := components(all, nodes)
	budget := linkWalkBudget
	for _, x := range blocks {
		s, d := x.edge.Src.node(), x.edge.Dst.node()
		if comp[s] == comp[d] && leads(adj, comp, d, s, &budget) {
			p.Notes = append(p.Notes, x.note)
			continue
		}
		adj[s] = append(adj[s], d)
		p.Links = append(p.Links, x.edge)
	}
}

// noteEarlier называет обоими ключами связи, которые получают задачи прежних импортов.
func noteEarlier(p *ImportPlan, f ImportFacts) {
	seq := map[int64]int64{}
	for _, r := range f.Imported {
		seq[r.Task] = r.Seq
	}
	key := func(e ImportEnd) string {
		n := seq[e.Task]
		if e.Row >= 0 {
			n = p.Issues[e.Row].Seq
		}
		return f.Target.Prefix + "-" + strconv.FormatInt(n, 10)
	}
	words := map[string]string{LinkBlocks: "blocks", linkDuplicates: "duplicates", linkRelates: "relates to"}
	for _, e := range p.Links {
		row := max(e.Src.Row, e.Dst.Row)
		if min(e.Src.Row, e.Dst.Row) >= 0 {
			continue
		}
		p.Notes = append(p.Notes, ImportNote{ImpLinkEarlier, p.Issues[row].Row, p.Issues[row].OrigKey,
			key(e.Src) + " " + words[e.Kind] + " " + key(e.Dst)})
	}
}

// leads — ведут ли рёбра компоненты от from к to; кончился бюджет — считается, что ведут.
func leads(adj map[int64][]int64, comp map[int64]int, from, to int64, budget *int) bool {
	seen := map[int64]bool{from: true}
	queue := []int64{from}
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if cur == to {
			return true
		}
		for _, n := range adj[cur] {
			if *budget--; *budget < 0 {
				return true
			}
			if !seen[n] && comp[n] == comp[from] {
				seen[n] = true
				queue = append(queue, n)
			}
		}
	}
	return false
}

// components — номера компонент сильной связности (Тарьян без рекурсии) для всего достижимого из nodes.
func components(adj map[int64][]int64, nodes []int64) map[int64]int {
	index, low, comp := map[int64]int{}, map[int64]int{}, map[int64]int{}
	on := map[int64]bool{}
	var stack []int64
	type frame struct {
		v    int64
		next int
	}
	n, count := 0, 0
	var call []frame
	push := func(v int64) {
		n++
		index[v], low[v], on[v] = n, n, true
		stack = append(stack, v)
		call = append(call, frame{v: v})
	}
	for _, root := range nodes {
		if index[root] != 0 {
			continue
		}
		push(root)
		for len(call) > 0 {
			top := &call[len(call)-1]
			v := top.v
			if top.next < len(adj[v]) {
				w := adj[v][top.next]
				top.next++
				if index[w] == 0 {
					push(w)
				} else if on[w] {
					low[v] = min(low[v], index[w])
				}
				continue
			}
			call = call[:len(call)-1]
			if len(call) > 0 {
				u := call[len(call)-1].v
				low[u] = min(low[u], low[v])
			}
			if low[v] == index[v] {
				count++
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					on[w], comp[w] = false, count
					if w == v {
						break
					}
				}
			}
		}
	}
	// Узел без рёбер наружу мог не попасть в обход: он сам себе компонента.
	for _, out := range adj {
		for _, w := range out {
			if comp[w] == 0 {
				count++
				comp[w] = count
			}
		}
	}
	return comp
}

// comments переносит комментарии записи в порядке дат; без даты — после датированных, в порядке колонок.
func comments(out *ImportIssue, it *intake.Item, source, now string, note func(kind, detail string)) {
	if len(it.Comments) == 0 {
		return
	}
	list := slices.Clone(it.Comments)
	slices.SortStableFunc(list, func(a, b intake.Comment) int {
		switch {
		case a.At != nil && b.At != nil:
			return a.At.Compare(*b.At)
		case a.At != nil:
			return -1
		case b.At != nil:
			return 1
		}
		return 0
	})
	for _, c := range list {
		head := "[" + source + "]"
		if a := strings.Join(strings.Fields(c.Author), " "); a != "" {
			head += " " + intake.Neutralize(clip(a, 200))
		}
		at := ""
		if c.At != nil {
			head += " · " + c.At.Format("2006-01-02 15:04")
			if at = c.At.UTC().Format(TimeLayout); at > now {
				note(ImpDateFuture, c.At.Format(time.DateOnly))
				at = ""
			}
		}
		if c.Whole {
			note(ImpCommentWhole, "")
		}
		text := strings.TrimSpace(head + "\n" + c.Text)
		out.Comments = append(out.Comments, ImportComment{Text: text, At: at})
	}
}
