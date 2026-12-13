//go:build !prod

package store

func PtrF(v float64) *float64 { return &v }
