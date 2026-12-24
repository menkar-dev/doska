package sys

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"sync"
)

// bootID отличает загрузки: время старта процесса считается от неё.
var bootID = sync.OnceValue(func() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
})

// startTime — время старта из /proc/<pid>/stat, поле 22; имя процесса в скобках может содержать пробелы.
func startTime(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 || f[0] == "Z" {
		return ""
	}
	return f[19] + "@" + bootID()
}

// marked — живые процессы с меткой запуска в окружении.
func marked(mark string) []int {
	if mark == "" {
		return nil
	}
	want := []byte(MarkEnv + "=" + mark)
	dirs, _ := os.ReadDir("/proc")
	var out []int
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		env, err := os.ReadFile("/proc/" + d.Name() + "/environ")
		if err != nil {
			continue
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			if bytes.Equal(kv, want) && startTime(pid) != "" {
				out = append(out, pid)
				break
			}
		}
	}
	return out
}
