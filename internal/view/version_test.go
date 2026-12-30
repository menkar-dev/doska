package view

import "testing"

func TestResolve(t *testing.T) {
	for _, c := range []struct{ stamp, module, want string }{
		{"0.9.1-snapshot.3.abcdef1", "v0.9.0", "0.9.1-snapshot.3.abcdef1"},
		{"", "v1.2.3", "1.2.3"},
		{"", "v1.2.3-rc.1", "1.2.3-rc.1"},
		{"", "v0.9.1-0.20261230101112-4a8dfc1abcde", "0.9.1-snapshot.4a8dfc1"},
		{"", "v0.9.1-0.20261230101112-4a8dfc1abcde+dirty", "0.9.1-snapshot.4a8dfc1+dirty"},
		{"", "v1.0.0-rc.1.0.20261230101112-4a8dfc1abcde", "1.0.0-snapshot.4a8dfc1"},
		{"", "v0.0.0-20261230101112-4a8dfc1abcde", release + "-snapshot.4a8dfc1"},
		{"", "(devel)", release + "+source"},
		{"", "", release + "+source"},
	} {
		if got := resolve(c.stamp, c.module); got != c.want {
			t.Errorf("resolve(%q, %q) = %q, want %q", c.stamp, c.module, got, c.want)
		}
	}
}
