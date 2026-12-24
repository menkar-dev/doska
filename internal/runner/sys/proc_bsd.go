//go:build !windows && !linux

package sys

import (
	"os/exec"
	"strconv"
	"strings"
)

func startTime(pid int) string {
	c := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	c.Env = []string{"LC_ALL=C", "TZ=UTC", "PATH=/bin:/usr/bin"}
	out, _ := c.Output()
	return strings.TrimSpace(string(out))
}

// marked — процессы с меткой в окружении. Окружение своих системных программ macOS не показывает.
func marked(mark string) []int {
	c := exec.Command("ps", "-A", "-E", "-ww", "-o", "pid=,command=")
	c.Env = []string{"LC_ALL=C", "PATH=/bin:/usr/bin"}
	out, _ := c.Output()
	return markedIn(string(out), mark)
}
