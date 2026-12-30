//go:build ui

package web

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestBrowserExtensionSettings(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("beta", "Бета")
		u.login()
		// installing is for a signed-in person, not for the harness's token
		u.open("/settings/workspace")
		u.installAsPerson(settingsZip(t, "1", capSettings))

		u.open("/settings/projects/beta")
		row := `.ext-p[data-ext="cap"] `
		if !u.jsBool(`document.querySelector('.ext-set').hidden`) {
			u.Errorf("settings are shown while the extension is off")
		}
		u.clickJS(row + `[data-ext-use]`)
		u.wait("fields appear", `!document.querySelector('.ext-set').hidden`)
		u.clickJS(`[data-sec="extensions"] [data-save]`)
		u.waitToast("Who", true)

		u.setValue(row+`[data-ext-set="who"]`, "alex")
		u.setValue(row+`[data-ext-set="mode"]`, "b")
		u.clickJS(`[data-sec="extensions"] [data-save]`)
		u.wait("saved and read again", `!!document.querySelector('[data-ext-set="who"][data-orig="alex"]') && !!document.querySelector('[data-ext-use][data-orig="true"]')`)
		var got struct {
			Extensions []struct {
				Settings []struct {
					Key   string
					Value any
				}
			}
		}
		u.api("GET", "/api/v1/projects/beta/extensions", nil, &got)
		var seen []string
		for _, s := range got.Extensions[0].Settings {
			if v, _ := s.Value.(string); v != "" {
				seen = append(seen, s.Key+"="+v)
			}
		}
		if strings.Join(seen, " ") != "who=alex mode=b" {
			u.Errorf("stored: %v", seen)
		}
		if n := u.jsInt(`document.querySelectorAll('.ext-miss').length`); n != 0 {
			u.Errorf("a warning about missing values: %d", n)
		}
	})
}

func (u *U) installAsPerson(pack []byte) {
	u.js(fmt.Sprintf(`window.TB.api("POST", "/api/v1/extensions", {package: %q}).then(() => true)`,
		base64.StdEncoding.EncodeToString(pack)), nil)
}
