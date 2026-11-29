//go:build unix

package articles

import (
	"os"
	"syscall"
)

func openRegular(root *os.Root, path string) (*os.File, error) {
	// Never block opening a FIFO swapped in after Lstat.
	return root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
