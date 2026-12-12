package jql

import "testing"

// Вид поля в реестре — из списка и согласован с классом, по которому JQL решает, что разрешено;
// у полей без условия JQL класса нет — там проверяется только вид.
func TestFieldTypeMatchesClass(t *testing.T) {
	allowed := map[fieldClass][]FieldType{
		fcEnum:        {FieldEnum, FieldUser, FieldKey},
		fcEnumNoEmpty: {FieldEnum},
		fcPriority:    {FieldEnum},
		fcKey:         {FieldKey},
		fcText:        {FieldText},
		fcDate:        {FieldDate},
		fcDateEmpty:   {FieldDate},
		FcNumber:      {FieldNumber},
		fcBool:        {FieldBool},
	}
	valid := map[FieldType]bool{FieldEnum: true, FieldText: true, FieldNumber: true, FieldDate: true, FieldUser: true, FieldKey: true, FieldBool: true}
	for _, f := range FieldRegistry {
		if f.Class == fcUnknown {
			if !valid[f.Type] {
				t.Errorf("поле %s: неизвестный вид %q", f.Key, f.Type)
			}
			continue
		}
		ok := false
		for _, ft := range allowed[f.Class] {
			ok = ok || f.Type == ft
		}
		if !ok {
			t.Errorf("поле %s: вид %q не подходит к классу %d", f.Key, f.Type, f.Class)
		}
	}
}
