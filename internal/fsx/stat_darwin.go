package fsx

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// sfDataless is SF_DATALESS of <sys/stat.h>: the file's content is not on this Mac.
const sfDataless = 0x40000000

func infoOf(fi fs.FileInfo) (Info, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return Info{}, fmt.Errorf("fsx: no stat information for %s", fi.Name())
	}
	return Info{
		Identity: Identity{
			Dev:     uint64(uint32(st.Dev)),
			Ino:     st.Ino,
			Size:    st.Size,
			MTimeNs: st.Mtimespec.Nano(),
		},
		Mode:     fi.Mode(),
		Nlink:    uint64(st.Nlink),
		Dataless: st.Flags&sfDataless != 0,
	}, nil
}

// VolumeOf returns st_dev, the filesystem type and the free space of path.
func VolumeOf(path string) (Volume, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return Volume{}, fmt.Errorf("fsx: %w", err)
	}
	info, err := infoOf(fi)
	if err != nil {
		return Volume{}, err
	}
	var sf unix.Statfs_t
	if err := unix.Statfs(path, &sf); err != nil {
		return Volume{}, fmt.Errorf("fsx: statfs %s: %w", path, err)
	}
	return Volume{
		Dev:              info.Identity.Dev,
		FSType:           unix.ByteSliceToString(sf.Fstypename[:]),
		FreeMB:           sf.Bavail * uint64(sf.Bsize) / (1 << 20),
		IgnoresOwnership: sf.Flags&unix.MNT_IGNORE_OWNERSHIP != 0,
	}, nil
}
