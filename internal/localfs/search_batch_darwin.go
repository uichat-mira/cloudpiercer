package localfs

// Amortize process launch while bounding the number of inherited handles.
const searchBatchSize = 16
const descriptorPrefix = "/dev/fd/"
