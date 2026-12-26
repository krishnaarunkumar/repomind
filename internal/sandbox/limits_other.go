//go:build !linux

package sandbox

import "errors"

// The analyzer process only runs on Linux, directly or in a container.
func limitSelf() error {
	return errors.New("analysis is only supported on Linux; on Windows and macOS use Docker Compose")
}
