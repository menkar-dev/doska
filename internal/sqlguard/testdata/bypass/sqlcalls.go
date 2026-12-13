// Доверие fragSQL: только x.SQL() у значения sqlq.Frag. Функции Trusted* — доверенные, Untrusted* — нет.
package bypass

import (
	"fmt"

	"github.com/menkar-dev/doska/internal/sqlq"
)

type other struct{}

func (other) SQL() string { return "" }

var fr = sqlq.Const("SELECT 1")

func TrustedFrag() string { return fr.SQL() }

func UntrustedConcat(x string) string { return fr.SQL() + x }

func UntrustedSprintf(x string) string { return fmt.Sprintf("%s %s", fr.SQL(), x) }

func UntrustedPointer() string { p := &fr; return p.SQL() }

func UntrustedOther() string { return other{}.SQL() }
