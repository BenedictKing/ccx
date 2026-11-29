//go:build !darwin

package config

// Windows 的 DACL 由 replaceConfigFile 保留。
func copyConfigACL(source, destination string) error { return nil }
