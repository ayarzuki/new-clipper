//go:build windows

package job

// pidAlive is unknown on Windows (a dev platform); the heartbeat alone decides.
func pidAlive(int) bool { return false }
