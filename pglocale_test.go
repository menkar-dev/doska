//go:build pg && !ui

package main

import (
	"testing"
)

// База в UTF-8, а lower()/upper()/ILIKE понимают кириллицу: от этого зависят поиск и JQL по тексту
// (DOSKA-126). Кластер в compose.yaml и в scripts/pg-test.sh создаётся с одним набором параметров
// initdb (--encoding=UTF8 --locale-provider=icu --icu-locale=und); тест падает, если кто-то
// развернул базу с локалью C/POSIX, где регистр кириллицы не меняется.
func TestPGLocaleFoldsCyrillic(t *testing.T) {
	raw := pgAdminURL(t)
	_, admin, err := pgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	var enc, lower, upper string
	var ilike bool
	err = admin.QueryRow(`SELECT pg_encoding_to_char(encoding), lower('ПриВет, Ёжик'), upper('привет, ёжик'),
		'Привет, Ёжик' ILIKE '%ЁЖИК'
		FROM pg_database WHERE datname = current_database()`).Scan(&enc, &lower, &upper, &ilike)
	if err != nil {
		t.Fatal(err)
	}
	if enc != "UTF8" {
		t.Errorf("кодировка базы %q, нужна UTF8", enc)
	}
	if lower != "привет, ёжик" {
		t.Errorf("lower(кириллица) = %q: локаль базы не знает регистра (нужны UTF-8 + ICU/libc-локаль)", lower)
	}
	if upper != "ПРИВЕТ, ЁЖИК" {
		t.Errorf("upper(кириллица) = %q", upper)
	}
	if !ilike {
		t.Error("ILIKE не нашёл кириллицу без учёта регистра")
	}
}
