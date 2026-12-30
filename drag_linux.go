package main

/*
#include <stdint.h>
*/
import "C"
import (
	"os"
	"runtime/cgo"
)

func isLink(s os.FileInfo) bool { return s.Mode()&os.ModeSymlink != 0 }

//export lanbeamDrop
func lanbeamDrop(handle C.uintptr_t, data *C.char, n C.int) {
	if data == nil || n <= 0 || n > 4<<20 {
		return
	}
	a := cgo.Handle(handle).Value().(*app)
	go a.handleDrop(C.GoStringN(data, n))
}

//export lanbeamTrayState
func lanbeamTrayState(handle C.uintptr_t, connected C.int) {
	a := cgo.Handle(handle).Value().(*app)
	a.trayReady.Store(connected != 0)
}

//export lanbeamWindowReady
func lanbeamWindowReady(handle C.uintptr_t) {
	a := cgo.Handle(handle).Value().(*app)
	a.watchWindow(linuxWindowCommand)
}
