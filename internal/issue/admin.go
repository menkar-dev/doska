package issue

import (
	"context"
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Сценарии настроек доски: версии, фильтры, проекты, процессы, метки, настройки проекта. Решения — здесь;
// хранилище за AdminTx только читает и пишет строки. События журнала задач идут через Sink, журнал
// настроек — через Audit.

// AdminRepo — порт сценариев настроек. Права: настройками распоряжается только администратор
// (сохранённые фильтры — исключение, их правила — в filters.go).
type AdminRepo interface {
	RequireAdmin(ctx context.Context) error
	// Reads — чтения вне единицы работы: план до записи, подготовка отказов.
	Reads() AdminReads
	// HasBackup — настроен ли снимок базы перед рискованной правкой; Backup его делает.
	HasBackup() bool
	Backup(ctx context.Context) error
	Write(ctx context.Context, fn func(AdminTx) error) error
}

// AdminReads — чтения сценариев настроек; в единице работы они видят её записи.
type AdminReads interface {
	ProjectReader
	VersionReader
	VersionReads
	FilterReads
	ProjectReads
	// Workflows — чтения процессов вне единицы работы; внутри неё сценарий берёт WorkflowTx.
	Workflows() WorkflowRepo
	LabelReads
	SettingsReads
	Today() string
	Stamp() string
}

// AdminTx — единица работы сценариев настроек: чтения плюс записи строк; решений в них нет.
type AdminTx interface {
	AdminReads
	Sink
	// WorkflowTx — репозиторий процессов над транзакцией этой единицы работы.
	WorkflowTx() WorkflowWrites
	VersionWrites
	FilterWrites
	ProjectWrites
	MoveOps
	LabelWrites
	SettingsWrites
	// Audit — запись журнала настроек: адресат и событие.
	Audit(author, subject string, e i18n.M) error
}

// ProjectReader — чтения, на которых решается, можно ли писать в проект.
type ProjectReader interface {
	// ProjectState — проект в архиве; found == false, если проекта нет.
	ProjectState(key string) (archived, found bool, err error)
	// OpenProjectKeys — ключи проектов не в архиве по возрастанию.
	OpenProjectKeys() ([]string, error)
}

// CheckProjectWritable — в проект можно писать (заводить задачи, переносить в него, править его задачи).
// Пустой проект — всегда.
func CheckProjectWritable(q ProjectReader, key string) error {
	if key == "" {
		return nil
	}
	archived, found, err := q.ProjectState(key)
	if err != nil {
		return err
	}
	if !found {
		keys, err := q.OpenProjectKeys()
		if err != nil {
			return err
		}
		return i18n.Invalid("err.project.unknown", key, strings.Join(keys, ", "))
	}
	if archived {
		return i18n.Invalid("err.project.archived", key)
	}
	return nil
}

var (
	reProjectKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,59}$`)
	reStatusKey  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	reColor      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// NormColor — цвет #rrggbb в нижнем регистре; пусто допустимо.
func NormColor(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if c != "" && !reColor.MatchString(c) {
		return "", i18n.Invalid("err.project.color", c)
	}
	return c, nil
}

// CheckName — непустое имя не длиннее max рун; what — как оно названо в отказе.
func CheckName(what i18n.Texter, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", i18n.Invalid("err.wf.empty_name", what)
	}
	if n := len([]rune(v)); n > max {
		return "", i18n.Invalid("err.wf.name_long", what, n, max)
	}
	return v, nil
}

// ProjectDetail — строка проекта, нужная правке.
type ProjectDetail struct {
	Name, Color, Prefix string
	Archived            bool
}
