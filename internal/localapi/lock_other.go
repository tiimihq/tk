//go:build !darwin && !linux

package localapi

import "fmt"

func lock(path string) (func(), error) {
	return nil, fmt.Errorf("Tiimi scratch service currently supports macOS and Linux")
}
