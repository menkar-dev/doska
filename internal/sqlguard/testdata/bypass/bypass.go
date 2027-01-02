// Fixture of the guard: the lines marked "want" must be reported, the others must not.
package bypass

import (
	"reflect"

	"github.com/menkar-dev/doska/internal/sqlq"
)

func raw[T ~string](f func(T) sqlq.Frag, s string) sqlq.Frag { return f(T(s)) }

func viaGeneric(s string) sqlq.Frag { return raw(sqlq.Const, s) } // want

func viaValue() { f := sqlq.Const; _ = f } // want

func viaReflect(s string) { reflect.ValueOf(sqlq.Const).Call([]reflect.Value{reflect.ValueOf(s)}) } // want

func viaVar(s string) sqlq.Frag { return sqlq.Const(s) } // want

func viaJoin(s string) sqlq.Frag { return sqlq.Join(s) } // want

func viaLiteral() sqlq.Frag { return sqlq.Frag{} } // want

func fine() sqlq.Frag {
	return sqlq.Join(`,`, sqlq.Const(`a`), sqlq.Arg(1))
}
