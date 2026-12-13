//go:build testkit && pg && !ui

package store

func MustVal[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
