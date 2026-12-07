//go:build !darwin

package fsx

import (
	"errors"
	"io/fs"
)

// errUnsupported: identity and volume checks are implemented for macOS only (D7). The stubs
// let the package build and its portable tests run on the development PC.
var errUnsupported = errors.New("fsx: only supported on macOS")

func infoOf(fi fs.FileInfo) (Info, error) {
	return Info{Mode: fi.Mode(), Identity: Identity{Size: fi.Size(), MTimeNs: fi.ModTime().UnixNano()}, Nlink: 1}, errUnsupported
}

// VolumeOf is not available outside macOS.
func VolumeOf(string) (Volume, error) { return Volume{}, errUnsupported }
