package issue

import "github.com/menkar-dev/doska/internal/i18n"

// RuleReads — чтения единицы работы, на которых решают правила записи задачи.
type RuleReads interface {
	ProjectReader
	VersionReader
	RefReads
	SprintRefReads
	LabelReads
	LabelWrites
	Audit(author, subject string, e i18n.M) error
}

// Rules — правила записи задачи над чтениями единицы работы: можно ли писать в проект, какая версия, спринт,
// задача и метки имеются в виду. Хранилище встраивает Rules в свою единицу работы и больше ничего не решает.
type Rules struct{ R RuleReads }

func (r Rules) ProjectWritable(project string) error { return CheckProjectWritable(r.R, project) }

func (r Rules) ResolveVersion(project, ref string) (*int64, error) {
	return ResolveVersion(r.R, project, ref)
}

func (r Rules) OpenVersion(id *int64) error { return OpenVersion(r.R, id) }

func (r Rules) ResolveSprint(ref string) (*int64, error) { return ResolveSprint(r.R, ref) }

func (r Rules) ResolveRef(ref string) (int64, error) { return ResolveRef(r.R, ref) }

func (r Rules) EnsureLabels(tags []string, create bool, author string) error {
	return EnsureLabels(r.R, tags, create, author)
}
