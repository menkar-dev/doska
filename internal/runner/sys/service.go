package sys

import (
	"encoding/xml"
	"fmt"
	"strings"
)

const serviceName = "doska-runner"

// unitText — служба пользователя systemd. KillMode=mixed: сигнал получает программа, агентов она заканчивает сама.
func unitText(exe, path string) string {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
	return fmt.Sprintf(`[Unit]
Description=Doska runner

[Service]
ExecStart="%s" run --background
Environment="PATH=%s"
Restart=on-failure
RestartSec=5
KillMode=mixed
TimeoutStopSec=60

[Install]
WantedBy=default.target
`, strings.ReplaceAll(esc.Replace(exe), "$", "$$"), esc.Replace(path))
}

// plistText — агент launchd. PATH пишется явно: у launchd он свой, и git с командой агента в нём не нашлись бы.
func plistText(exe, path string) string {
	esc := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key><array><string>%s</string><string>run</string><string>--background</string></array>
	<key>EnvironmentVariables</key><dict><key>PATH</key><string>%s</string></dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
	<key>ExitTimeOut</key><integer>60</integer>
</dict>
</plist>
`, serviceName, esc(exe), esc(path))
}
