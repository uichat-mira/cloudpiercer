package main

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func registerUserCLIPath(root string) error {
	if strings.ContainsAny(root, ";\r\n%") {
		return errors.New("installation path cannot be represented in user PATH")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	path, kind, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		path = ""
		kind = registry.SZ
	} else if err != nil {
		return err
	}
	expanded := path
	if kind == registry.EXPAND_SZ {
		expanded, err = registry.ExpandString(path)
		if err != nil {
			return err
		}
	}
	if pathContains(expanded, root) {
		return nil
	}
	if path != "" && !strings.HasSuffix(path, ";") {
		path += ";"
	}
	path += root
	switch kind {
	case registry.SZ:
		err = k.SetStringValue("Path", path)
	case registry.EXPAND_SZ:
		err = k.SetExpandStringValue("Path", path)
	default:
		return errors.New("unsupported user PATH registry type")
	}
	if err != nil {
		return err
	}
	// Notify the desktop shell of a user environment change. A running
	// terminal still retains its original process environment.
	value, _ := windows.UTF16PtrFromString("Environment")
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	var result uintptr
	ok, _, _ := proc.Call(0xffff, 0x001a, 0, uintptr(unsafe.Pointer(value)), 2, 2000, uintptr(unsafe.Pointer(&result)))
	if ok == 0 {
		fmt.Println("User PATH saved. Sign out and back in if new terminals do not see it.")
	}
	return nil
}
