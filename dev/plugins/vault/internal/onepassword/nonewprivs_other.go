//go:build !linux

package onepassword

func noNewPrivs() bool { return false }
