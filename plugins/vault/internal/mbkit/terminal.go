package mbkit

import (
	"os"
	"syscall"
	"unsafe"
)

// IsTerminal reports whether f is a terminal: only one has a window size. The
// null device is a character device too, so the file mode does not tell.
func IsTerminal(f *os.File) bool {
	var size [4]uint16
	return ioctl(f, syscall.TIOCGWINSZ, unsafe.Pointer(&size))
}

// KeepTerminal returns a function that gives the terminal back the settings it
// has now, for after a program that may die without doing it.
func KeepTerminal() (restore func()) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return func() {}
	}
	var before syscall.Termios
	known := ioctl(tty, getSettings, unsafe.Pointer(&before))
	return func() {
		defer tty.Close()
		var now syscall.Termios
		var foreground int32
		// In the background the terminal belongs to the shell, which changes the
		// settings for its own prompt.
		if known && ioctl(tty, getSettings, unsafe.Pointer(&now)) && now != before &&
			ioctl(tty, syscall.TIOCGPGRP, unsafe.Pointer(&foreground)) && int(foreground) == syscall.Getpgrp() {
			ioctl(tty, setSettings, unsafe.Pointer(&before))
		}
	}
}

func ioctl(f *os.File, request uintptr, arg unsafe.Pointer) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(arg))
	return errno == 0
}
