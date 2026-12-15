package localprocess

import (
	"crypto/rand"
	"errors"
	"github.com/Microsoft/go-winio"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The standard Windows anonymous pipe is synchronous (no Go deadlines).
// Create a private one-way named pipe with an overlapped host end and a
// synchronous child end; Microsoft go-winio owns host I/O completion/cancel.
// The name is not published, remote clients are rejected, and the current
// user's SID alone can open another endpoint.
type deadlinePipe interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

type hostPipe struct{ deadlinePipe }

func pipeError(err error) error {
	if errors.Is(err, winio.ErrTimeout) {
		return os.ErrDeadlineExceeded
	}
	if errors.Is(err, winio.ErrFileClosed) {
		return os.ErrClosed
	}
	return err
}
func (p *hostPipe) Read(b []byte) (int, error) {
	n, err := p.deadlinePipe.Read(b)
	return n, pipeError(err)
}
func (p *hostPipe) Write(b []byte) (int, error) {
	n, err := p.deadlinePipe.Write(b)
	return n, pipeError(err)
}

func processPipe(hostReads bool) (host *hostPipe, child *os.File, err error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	name, err := windows.UTF16PtrFromString("\\\\.\\pipe\\cloudpiercer-" + rand.Text())
	if err != nil {
		return nil, nil, err
	}
	mode, access := uint32(windows.PIPE_ACCESS_OUTBOUND), uint32(windows.GENERIC_READ)
	if hostReads {
		mode, access = windows.PIPE_ACCESS_INBOUND, windows.GENERIC_WRITE
	}
	h, err := windows.CreateNamedPipe(name, mode|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE, windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 64<<10, 64<<10, 0, &sa)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			windows.CloseHandle(h)
		}
	}()
	c, err := windows.CreateFile(name, access, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			windows.CloseHandle(c)
		}
	}()
	// The client connected synchronously before this call.
	if err = windows.ConnectNamedPipe(h, &windows.Overlapped{}); err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil, nil, err
	}
	f, err := winio.NewOpenFile(h)
	if err != nil {
		return nil, nil, err
	}
	// NewOpenFile in the pinned go-winio release returns a deadline-capable
	// win32File; the public return type is io.ReadWriteCloser.
	host = &hostPipe{deadlinePipe: f.(deadlinePipe)}
	return host, os.NewFile(uintptr(c), "process-child-pipe"), nil
}
