package localfs

import (
	"context"
	"errors"
	"os"
)

func renameBetweenRoots(context.Context, *os.Root, string, *os.Root, string) error {
	return errors.ErrUnsupported
}
