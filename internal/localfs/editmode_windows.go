package localfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Mode().Perm() only reflects the read-only attribute on Windows. A same-
// directory replacement inherits its own security descriptor. Compare the
// actual owner, group and discretionary ACL before writing even one byte.
func checkSource(f *os.File, old, current fs.FileInfo, _ bool) (replacementCheck, error) {
	if !sameEditMetadata(old, current) {
		return nil, fs.ErrInvalid
	}
	source, err := ordinaryDescriptor(f)
	if err != nil {
		return nil, err
	}
	return func(tmp *os.File) error {
		staged, err := ordinaryDescriptor(tmp)
		if err != nil {
			return err
		}
		if source.security != staged.security {
			return errors.ErrUnsupported
		}
		if source.notIndexed != staged.notIndexed {
			// Preserve an explicit indexing attribute even when the
			// staging entry inherits a different value from its parent.
			return setIndexingAttribute(tmp, source.notIndexed)
		}
		return nil
	}, nil
}

type fileDescriptor struct {
	security   string
	notIndexed bool
}

func ordinaryDescriptor(f *os.File) (fileDescriptor, error) {
	defer runtime.KeepAlive(f)
	h := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fileDescriptor{}, err
	}
	const ordinary = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED
	if info.NumberOfLinks != 1 || info.FileAttributes&^ordinary != 0 {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	// FILE_STREAM_INFO requires 8-byte alignment, including on x64.
	// A byte array on the Go stack does not guarantee that alignment.
	// A replacement must not silently discard another data stream.
	var aligned [8]uint64
	stream := unsafe.Slice((*byte)(unsafe.Pointer(&aligned[0])), int(unsafe.Sizeof(aligned)))
	if err := windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, &stream[0], uint32(len(stream))); err != nil {
		return fileDescriptor{}, fmt.Errorf("query file streams: %w", err)
	}
	if !onlyDefaultStream(stream) {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	const fields = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, fields)
	if err != nil {
		return fileDescriptor{}, err
	}
	if !sd.IsValid() {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	group, _, err := sd.Group()
	if err != nil || group == nil || !group.IsValid() {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	descriptor := sd.String()
	if descriptor == "" {
		return fileDescriptor{}, errors.ErrUnsupported
	}
	return fileDescriptor{security: descriptor, notIndexed: info.FileAttributes&windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED != 0}, nil
}

// FILE_BASIC_INFO uses zero timestamps to leave existing timestamps alone.
// Operate on the staged handle; never reopen a path outside the pinned root.
func setIndexingAttribute(f *os.File, notIndexed bool) error {
	defer runtime.KeepAlive(f)
	var basic struct {
		creation, access, write, change int64
		attributes                      uint32
		padding                         uint32
	}
	basic.attributes = windows.FILE_ATTRIBUTE_ARCHIVE
	if notIndexed {
		basic.attributes |= windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED
	}
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)))
}

func sameEditMetadata(old, current fs.FileInfo) bool { return old.Mode() == current.Mode() }

func prepareEditMode(f *os.File, old fs.FileInfo) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode() != old.Mode() {
		return errors.ErrUnsupported
	}
	return nil
}
