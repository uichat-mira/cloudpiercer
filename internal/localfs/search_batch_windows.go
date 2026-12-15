package localfs

// Go's Windows exec does not support ExtraFiles. stdin still passes the
// authorized open file itself, without re-opening an unpinned host path.
const searchBatchSize = 1
const descriptorPrefix = ""
