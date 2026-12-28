//go:build !windows && !darwin && !linux

package sys

func (s Secrets) loadSystem() ([]byte, error) { return nil, ErrNoStore }
func (s Secrets) saveSystem([]byte) error     { return ErrNoStore }
func (s Secrets) deleteSystem() error         { return nil }
