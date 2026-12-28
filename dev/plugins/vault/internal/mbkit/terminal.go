package mbkit

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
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

// The frames and the color of "mbkit ui spin".
var frames = []string{"⣾", "⣽", "⣻", "⢿", "⡿", "⣟", "⣯", "⣷"}

// brandColor returns what turns the orange of the brand on and off, or the
// closest one the terminal has, and nothing without color.
func brandColor(getenv func(string) string) (on, off string) {
	colors := getenv("COLORTERM")
	switch {
	case getenv("NO_COLOR") != "":
		return "", ""
	case colors == "truecolor" || colors == "24bit":
		return "\x1b[38;2;241;78;19m", "\x1b[39m"
	case strings.Contains(getenv("TERM"), "256color"):
		return "\x1b[38;5;202m", "\x1b[39m"
	}
	return "", ""
}

// ShowWait draws an animated line with text on the screen until stop is called,
// which erases it. "mbkit ui spin" does not fit a program that may ask for a
// password: it takes the keyboard and keeps what the program prints. Here the
// cursor stays after the text, so what the program prints is never overwritten,
// and nothing is drawn while the settings of the terminal are changed.
func ShowWait(text string) (stop func()) {
	screen := os.Stderr
	var size [4]uint16
	var before syscall.Termios
	if os.Getenv("MB_QUIET") == "1" || os.Getenv("TERM") == "dumb" ||
		!ioctl(screen, syscall.TIOCGWINSZ, unsafe.Pointer(&size)) || !ioctl(screen, getSettings, unsafe.Pointer(&before)) {
		return func() {}
	}
	// Erasing reaches one line only, so the text cannot wrap. A size of 0 is unknown.
	if columns := int(size[1]); columns > 0 && columns < len(text)+4 {
		return func() {}
	}
	const erase = "\r\x1b[K"
	on, off := brandColor(os.Getenv)
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		drawn := false
		for i := 0; ; i++ {
			select {
			case <-done:
				if drawn {
					_, _ = screen.WriteString(erase)
				}
				return
			case <-tick.C:
			}
			var now syscall.Termios
			var foreground int32
			drawn = ioctl(screen, getSettings, unsafe.Pointer(&now)) && now == before &&
				ioctl(screen, syscall.TIOCGPGRP, unsafe.Pointer(&foreground)) && int(foreground) == syscall.Getpgrp()
			if drawn {
				_, _ = screen.WriteString(erase + on + frames[i%len(frames)] + off + " " + text + " ")
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(done)
		<-ended
	})
}

func ioctl(f *os.File, request uintptr, arg unsafe.Pointer) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(arg))
	return errno == 0
}
