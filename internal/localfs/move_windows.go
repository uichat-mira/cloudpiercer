package localfs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Native FILE_RENAME_INFORMATION accepts the target directory handle and
// a single UTF-16 name. Keep both parents pinned throughout the rename.
// https://learn.microsoft.com/windows-hardware/drivers/ddi/ntifs/ns-ntifs-_file_rename_information
func renameBetweenRoots(ctx context.Context, src *os.Root, from string, dst *os.Root, to string) error {
	fromDir, err := src.Open(filepath.Dir(from))
	if err != nil {
		return err
	}
	defer fromDir.Close()
	toDir, err := dst.Open(filepath.Dir(to))
	if err != nil {
		return err
	}
	defer toDir.Close()

	leaf := filepath.Base(from)
	name, err := windows.NewNTUnicodeString(leaf)
	if err != nil {
		return err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(fromDir.Fd()),
		ObjectName:    name,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var source windows.Handle
	err = windows.NtCreateFile(&source, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		&attrs, &windows.IO_STATUS_BLOCK{}, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return renameStatus(err)
	}
	defer windows.CloseHandle(source)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(source, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		return errors.ErrUnsupported
	}

	target, err := windows.UTF16FromString(filepath.Base(to))
	if err != nil {
		return err
	}
	// NTFS names are at most 255 UTF-16 code units. The native structure
	// has a variable-length FileName tail; a fixed buffer covers one leaf.
	var request struct {
		replace  uint32
		root     windows.Handle
		length   uint32
		filename [260]uint16
	}
	if len(target) > len(request.filename) {
		return fs.ErrInvalid
	}
	request.replace = 1 // Match the native rename contract.
	request.root = windows.Handle(toDir.Fd())
	request.length = uint32(2 * (len(target) - 1))
	copy(request.filename[:], target)
	if err := ctx.Err(); err != nil {
		return err
	}
	return renameStatus(windows.NtSetInformationFile(source, &windows.IO_STATUS_BLOCK{},
		(*byte)(unsafe.Pointer(&request)), uint32(unsafe.Sizeof(request)), windows.FileRenameInformation))
}

func renameStatus(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}

func isCrossDevice(err error) bool     { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }
func isMoveLink(info fs.FileInfo) bool { return info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 }
