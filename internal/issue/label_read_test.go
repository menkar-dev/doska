package issue

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// lblRepo — хранение меток в памяти: правила проверяются без базы.
type lblRepo struct {
	LabelRepo
	list map[string]*Label
}

func (r lblRepo) Label(_ context.Context, key string) (*Label, bool, error) {
	l, ok := r.list[key]
	return l, ok, nil
}

func (r lblRepo) LabelKeys(context.Context) ([]string, error) { return []string{"api", "ui"}, nil }

func TestLoadLabel(t *testing.T) {
	ui := &Label{Key: "ui", Name: "UI"}
	r := lblRepo{list: map[string]*Label{"ui": ui}}
	if l, err := LoadLabel(context.Background(), r, "ui"); err != nil || l != ui {
		t.Errorf("есть метка: %v %v", l, err)
	}
	if _, err := LoadLabel(context.Background(), r, "x"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет метки — NotFound: %v", err)
	}
}

// lblTx — единица работы: считает «быстрые» метки и записи журнала.
type lblTx struct {
	lblRepo
	quick, audit []string
	hidden       map[string]bool
}

// Невидимая метка: без create — «нет такой», с create — используется молча, без вставки и записи журнала.
func TestEnsureLabelsHidden(t *testing.T) {
	ctx := context.Background()
	tx := &lblTx{lblRepo: lblRepo{list: map[string]*Label{"ui": {Key: "ui"}, "far": {Key: "far"}}}, hidden: map[string]bool{"far": true}}
	var le *LabelsError
	if err := EnsureLabels(ctx, tx, []string{"far", "ui"}, false, "a"); !errors.As(err, &le) || len(le.Missing) != 1 || le.Missing[0] != "far" {
		t.Errorf("невидимая без create: %v", err)
	}
	if err := EnsureLabels(ctx, tx, []string{"far", "new"}, true, "a"); err != nil {
		t.Fatal(err)
	}
	if len(tx.quick) != 1 || tx.quick[0] != "new" || len(tx.audit) != 1 {
		t.Errorf("заведены %v, журнал %v", tx.quick, tx.audit)
	}
}

func (t *lblTx) LabelTx() LabelTx { return t }
func (t *lblTx) LabelSeen(_ context.Context, key string) (exists, seen bool, err error) {
	_, exists = t.list[key]
	return exists, exists && !t.hidden[key], nil
}
func (t *lblTx) InsertLabel(context.Context, string, string, string, string) error {
	return nil
}
func (t *lblTx) InsertQuickLabel(_ context.Context, key string) error {
	t.quick = append(t.quick, key)
	return nil
}
func (t *lblTx) SaveLabel(context.Context, string, string, string, string) error { return nil }
func (t *lblTx) RemoveLabel(context.Context, string) error                       { return nil }
func (t *lblTx) Audit(_ context.Context, _, subject string, _ i18n.M) error {
	t.audit = append(t.audit, subject)
	return nil
}

func TestEnsureLabels(t *testing.T) {
	ctx := context.Background()
	tx := &lblTx{lblRepo: lblRepo{list: map[string]*Label{"ui": {Key: "ui"}}}}

	if err := EnsureLabels(ctx, tx, []string{"ui"}, false, "a"); err != nil {
		t.Fatalf("метка есть: %v", err)
	}
	err := EnsureLabels(ctx, tx, []string{"ui", "new"}, false, "a")
	var le *LabelsError
	if !errors.As(err, &le) || len(le.Missing) != 1 || le.Missing[0] != "new" || len(le.Existing) != 2 {
		t.Fatalf("нет метки без create — LabelsError со списком: %v", err)
	}
	if err := EnsureLabels(ctx, tx, []string{"new"}, true, "a"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(tx.quick) != 1 || tx.quick[0] != "new" || len(tx.audit) != 1 || tx.audit[0] != "label:new" {
		t.Errorf("завели %v, журнал %v", tx.quick, tx.audit)
	}
	long := make([]rune, 61)
	for i := range long {
		long[i] = 'x'
	}
	if err := EnsureLabels(ctx, tx, []string{string(long)}, true, "a"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("длинный ключ: %v", err)
	}
}
