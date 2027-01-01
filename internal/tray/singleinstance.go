package tray

import (
	"sync"

	"golang.org/x/sys/windows"
)

const mutexName = `Local\EstralMayhemSync`

// Acquire tries to obtain the single-instance named Windows mutex.
// It returns ok=false when another instance (or caller in this process)
// already holds the mutex.
func Acquire() (release func(), ok bool) {
	name, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, false
	}

	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, false
	}

	var once sync.Once
	release = func() {
		once.Do(func() {
			_ = windows.CloseHandle(h)
		})
	}
	return release, true
}
