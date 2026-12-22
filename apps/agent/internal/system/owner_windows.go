package system

import "io/fs"

// Owner non ha un equivalente numerico su Windows.
func Owner(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
