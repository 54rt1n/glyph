//go:build !unix

package articles

import "os"

func openRegular(root *os.Root, path string) (*os.File, error) { return root.Open(path) }
