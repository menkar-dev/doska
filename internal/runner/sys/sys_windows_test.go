package sys

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestRunEntry(t *testing.T) {
	const key = `Software\doska-runner-test`
	defer registry.DeleteKey(registry.CURRENT_USER, key)
	if err := putRun(key, `C:\Program Files\doska-runner.exe`); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if v, _, err := k.GetStringValue(serviceName); err != nil || v != `"C:\Program Files\doska-runner.exe" start` {
		t.Errorf("%q %v", v, err)
	}
	for range 2 {
		if err := dropRun(key); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := k.GetStringValue(serviceName); err == nil {
		t.Error("запись осталась")
	}
}
