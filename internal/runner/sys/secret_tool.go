//go:build !windows

package sys

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
)

// tool запускает утилиту хранилища. При запертой связке ключей она ждёт диалога, который в фоне никто не увидит,
// поэтому срок обязателен.
func (s Secrets) tool(in []byte, name string, args ...string) (out, errOut []byte, err error) {
	wait := s.Wait
	if wait == 0 {
		wait = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.WaitDelay = time.Second
	c.Stdin = bytes.NewReader(in)
	var o, e bytes.Buffer
	c.Stdout, c.Stderr = &o, &e
	err = c.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("%w: %s did not answer in %s, the keyring is probably locked: unlock it, or keep the token in a file with doska-runner login -file",
			ErrNoStore, filepath.Base(name), wait)
	}
	return o.Bytes(), e.Bytes(), err
}
