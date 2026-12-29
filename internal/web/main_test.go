//go:build !ui

package web

import (
	"os"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestMain(m *testing.M) { os.Exit(store.PgTestMain(m)) }
