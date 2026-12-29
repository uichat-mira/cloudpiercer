package main

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// On Android the process executable can be the OS loader. Never install
// that loader as the client or trust argv[0] as a replacement path.
func deviceExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil || runtime.GOOS != "android" || (filepath.Base(exe) != "linker64" && filepath.Base(exe) != "linker") {
		return exe, err
	}
	return mappedProgram()
}

// Resolve the file backing our own text segment and check its inode before
// using it for the portable copy and the provider's protected-path list.
func mappedProgram() (string, error) {
	maps, err := os.Open("/proc/self/maps")
	if err != nil {
		return "", err
	}
	defer maps.Close()
	pc := uint64(reflect.ValueOf(mappedProgram).Pointer())
	lines := bufio.NewScanner(maps)
	for lines.Scan() {
		line := lines.Text()
		fields := strings.Fields(line)
		if len(fields) < 6 || !strings.Contains(fields[1], "x") {
			continue
		}
		from, to, ok := strings.Cut(fields[0], "-")
		if !ok {
			continue
		}
		lo, e1 := strconv.ParseUint(from, 16, 64)
		hi, e2 := strconv.ParseUint(to, 16, 64)
		if e1 != nil || e2 != nil || pc < lo || pc >= hi {
			continue
		}
		i := strings.IndexByte(line, '/')
		ino, e := strconv.ParseUint(fields[4], 10, 64)
		if i < 0 || e != nil || ino == 0 {
			break
		}
		path := line[i:]
		stat, e := os.Stat(path)
		if e != nil || !stat.Mode().IsRegular() || stat.Sys().(*syscall.Stat_t).Ino != ino {
			break
		}
		return path, nil
	}
	if err := lines.Err(); err != nil {
		return "", err
	}
	return "", errors.New("cannot identify the running Android client image; installation stopped")
}
