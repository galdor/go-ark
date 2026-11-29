package utils

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"slices"
)

func UnwrapStdError(err error, names ...string) error {
	var fsErr *fs.PathError
	var linkErr *os.LinkError
	var opErr *net.OpError

	if errors.As(err, &fsErr) && slices.Contains(names, fsErr.Op) {
		return fsErr.Err
	} else if errors.As(err, &linkErr) && slices.Contains(names, linkErr.Op) {
		return linkErr.Err
	} else if errors.As(err, &opErr) && slices.Contains(names, opErr.Op) {
		return opErr.Err
	}

	return err
}
