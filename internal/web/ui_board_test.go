//go:build ui

package web

// Общее для UI-тестов доски в духе YouTrack; сами тесты — ui_board62_test.go … ui_board65_test.go.

import (
	"fmt"

	"github.com/menkar-dev/doska/internal/workflow"
)

var wipOne = 1

var laneStatuses = []workflow.WStatus{
	{Key: "todo", Label: "Backlog", Category: "backlog", Color: "#868e96"},
	{Key: "ready", Label: "To Do", Category: "active", Color: "#5c7080", Queue: true},
	{Key: "doing", Label: "In Progress", Category: "active", Color: "#3b5bdb", WIP: &wipOne},
	{Key: "review", Label: "Code Review", Category: "active", Color: "#1098ad"},
	{Key: "done", Label: "Done", Category: "done", Color: "#2b8a3e"},
	{Key: "cancelled", Label: "Won't Do", Category: "cancelled", Color: "#adb5bd"},
}

// clickJS — щелчок по элементу событием из страницы: карточки и кнопки дорожек
// могут быть за краем прокрутки доски, а настоящий щелчок мышью их не достанет.
func (u *U) clickJS(sel string) {
	var ok bool
	u.js(fmt.Sprintf(`(() => { const el = document.querySelector(%s); if (!el) return false; el.scrollIntoView({block: "center", inline: "center"}); el.click(); return true; })()`, jsq(sel)), &ok)
	if !ok {
		u.Fatalf("нет элемента %s", sel)
	}
}
