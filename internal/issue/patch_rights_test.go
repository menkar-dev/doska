package issue

import (
	"reflect"
	"slices"
	"testing"
)

func TestEveryPatchFieldHasARight(t *testing.T) {
	typ := reflect.TypeFor[Patch]()
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		perm, ok := patchRights[name]
		if !ok || perm != "" && !ValidPermission(perm) {
			t.Errorf("Patch.%s has no row in patchRights (%q)", name, perm)
		}
	}
	for name := range patchRights {
		if _, ok := typ.FieldByName(name); !ok {
			t.Errorf("patchRights names no field %s", name)
		}
	}
}

func TestPatchPermsAsksForEveryRightNeeded(t *testing.T) {
	s := "x"
	got := PatchPerms(Patch{Title: &s, Priority: &s, Assignee: &s, Status: &s, Comment: "c", Author: "a"})
	want := []string{PermTransition, PermComment, PermEdit, PermPlan, PermTake}
	if !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	if got := PatchPerms(Patch{Comment: "  "}); !slices.Equal(got, []string{PermEdit}) {
		t.Fatalf("blank comment: %v", got)
	}
}
