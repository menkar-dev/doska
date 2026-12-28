package intake

import "strings"

// Поля, в которые отображаются колонки. Пустое — колонка не переносится.
const (
	FKey      = "key"
	FID       = "id"
	FTitle    = "title"
	FDesc     = "description"
	FType     = "type"
	FStatus   = "status"
	FPriority = "priority"
	FEstimate = "estimate"
	FAssignee = "assignee"
	FReporter = "reporter"
	FLabels   = "labels"
	FDue      = "due"
	FCreated  = "created"
	FUpdated  = "updated"
	FResolved = "resolved"
	FParent   = "parent"
	FComment  = "comment"
	FLink     = "link"
	FVersion  = "version"
	FSprint   = "sprint"
	FAttach   = "attachment"
)

// Fields — поля в порядке списка выбора.
var Fields = []string{FTitle, FDesc, FType, FStatus, FPriority, FEstimate, FAssignee, FReporter, FLabels, FDue,
	FCreated, FUpdated, FResolved, FParent, FComment, FLink, FVersion, FSprint, FAttach, FKey, FID}

// manyColumns — поле, в которое идут несколько колонок сразу.
func manyColumns(f string) bool {
	switch f {
	case FLabels, FParent, FComment, FLink, FVersion, FSprint, FAttach:
		return true
	}
	return false
}

// linkHeader — «Inward issue link (Blocks)»: тип связи и её направление. Иной заголовок — тип из него, наружу.
func linkHeader(h string) (typ string, outward, ok bool) {
	low := strings.ToLower(h)
	for _, p := range []string{"inward issue link (", "outward issue link ("} {
		if strings.HasPrefix(low, p) && strings.HasSuffix(low, ")") {
			return strings.TrimSpace(h[len(p) : len(h)-1]), p[0] == 'o', true
		}
	}
	return h, true, false
}

// names — заголовки Jira и обычные названия колонок (в нижнем регистре) в порядке предпочтения.
var names = []struct {
	field string
	heads []string
}{
	{FKey, []string{"issue key", "key", "ключ"}},
	{FID, []string{"issue id", "id"}},
	{FTitle, []string{"summary", "title", "name", "subject", "название", "заголовок", "тема"}},
	{FDesc, []string{"description", "описание"}},
	{FType, []string{"issue type", "type", "тип"}},
	{FStatus, []string{"status", "state", "статус"}},
	{FPriority, []string{"priority", "приоритет"}},
	{FEstimate, []string{"custom field (story points)", "custom field (story point estimate)", "story points", "story point estimate", "estimate", "points", "оценка"}},
	{FAssignee, []string{"assignee", "исполнитель"}},
	{FReporter, []string{"reporter", "автор"}},
	{FLabels, []string{"labels", "label", "tags", "метки"}},
	{FDue, []string{"due date", "due", "срок"}},
	{FCreated, []string{"created", "создано", "создана"}},
	{FUpdated, []string{"updated", "обновлено"}},
	{FResolved, []string{"resolved", "closed", "решено"}},
	{FParent, []string{"parent id", "parent", "parent key", "custom field (epic link)", "epic link", "custom field (parent link)"}},
	{FComment, []string{"comment", "comments", "комментарий"}},
	{FVersion, []string{"fix version/s", "fix versions", "fix version"}},
	{FSprint, []string{"sprint", "custom field (sprint)", "спринт"}},
	{FAttach, []string{"attachment", "attachments", "вложение"}},
}

// Recognise — выгрузка Jira узнаётся по своим колонкам.
func Recognise(header []string) string {
	have := map[string]bool{}
	for _, h := range header {
		have[strings.ToLower(h)] = true
	}
	if have["summary"] && have["issue key"] && (have["issue id"] || have["issue type"]) {
		return SourceJira
	}
	return SourceCSV
}

// Guess предлагает поле каждой колонке по заголовку. Повторяющиеся колонки (Labels) получают поле все.
func Guess(header []string) []string {
	out := make([]string, len(header))
	for _, n := range names {
		taken := false
		for _, head := range n.heads {
			for i, h := range header {
				if out[i] != "" || !strings.EqualFold(h, head) || (taken && !manyColumns(n.field)) {
					continue
				}
				out[i], taken = n.field, true
			}
		}
	}
	for i, h := range header {
		if _, _, ok := linkHeader(h); ok && out[i] == "" {
			out[i] = FLink
		}
	}
	return out
}

// NormMapping приводит присланное отображение к длине заголовка: неизвестное поле и повтор одиночного — «не переносить».
func NormMapping(header, mapping []string) []string {
	out := make([]string, len(header))
	seen := map[string]bool{}
	for i := range out {
		if i >= len(mapping) {
			continue
		}
		for _, f := range Fields {
			if mapping[i] == f && (manyColumns(f) || !seen[f]) {
				out[i], seen[f] = f, true
			}
		}
	}
	return out
}

// Has — отображено ли поле.
func Has(mapping []string, field string) bool {
	for _, f := range mapping {
		if f == field {
			return true
		}
	}
	return false
}
