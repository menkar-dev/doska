package web

import (
	"os"
	"regexp"
	"testing"
)

// Базовые образы закреплены по digest, а Go образа тот же, что в go.mod.
func TestDockerfilePinsImages(t *testing.T) {
	df, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	from := regexp.MustCompile(`(?m)^FROM (\S+)`).FindAllStringSubmatch(string(df), -1)
	if len(from) == 0 {
		t.Fatal("в Dockerfile нет FROM")
	}
	pinned := regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	for _, m := range from {
		if !pinned.MatchString(m[1]) {
			t.Errorf("образ без digest: %s", m[1])
		}
	}
	img := regexp.MustCompile(`(?m)^FROM golang:(\d+\.\d+\.\d+)-alpine`).FindSubmatch(df)
	tc := regexp.MustCompile(`(?m)^toolchain go(\S+)`).FindSubmatch(mod)
	if img == nil || tc == nil || string(img[1]) != string(tc[1]) {
		t.Errorf("версия Go с патчем: в Dockerfile %q, в go.mod %q", img, tc)
	}
}
