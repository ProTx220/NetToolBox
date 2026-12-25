//go:build !windows

package safefile

func sharing(error) bool { return false }
