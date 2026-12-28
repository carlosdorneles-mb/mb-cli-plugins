package mbkit

import "syscall"

const getSettings, setSettings = syscall.TCGETS, syscall.TCSETS
