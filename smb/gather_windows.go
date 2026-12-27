package smb

import "os"

// recordOf: Windows does not name the record size of a file, nothing is joined there
var recordOf = func(f *os.File) (rec, size int64) { return 0, 0 }
