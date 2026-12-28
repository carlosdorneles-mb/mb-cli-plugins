package mbkit

import "syscall"

const getSettings, setSettings = syscall.TIOCGETA, syscall.TIOCSETA
