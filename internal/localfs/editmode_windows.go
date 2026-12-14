package localfs

import (
	"errors"
	"io/fs"
	"os"
	"runtime"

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
		if source != staged {
			return errors.ErrUnsupported
		}
		return nil
	}, nil
}

func ordinaryDescriptor(f *os.File) (string, error) {
	defer runtime.KeepAlive(f)
	h := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", err
	}
	const ordinary = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_ATTRIBUTE_ARCHIVE
	if info.NumberOfLinks != 1 || info.FileAttributes&^ordinary != 0 {
		return "", errors.ErrUnsupported
	}
	// A replacement must not silently discard a second data stream.
	var stream [64]byte
	if err := windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, &stream[0], uint32(len(stream))); err != nil {
		return "", err
	}
	if !onlyDefaultStream(stream[:]) {
		return "", errors.ErrUnsupported
	}
	const fields = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, fields)
	if err != nil {
		return "", err
	}
	if !sd.IsValid() {
		return "", errors.ErrUnsupported
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return "", errors.ErrUnsupported
	}
	group, _, err := sd.Group()
	if err != nil || group == nil || !group.IsValid() {
		return "", errors.ErrUnsupported
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return "", errors.ErrUnsupported
	}
	descriptor := sd.String()
	if descriptor == "" {
		return "", errors.ErrUnsupported
	}
	return descriptor, nil
}
