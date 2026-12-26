package workspace

import "time"

// MetadataRequestTimeout covers RPCs that may run a metadata generation turn on the daemon (five minute deadline) before they return.
const MetadataRequestTimeout = 6 * time.Minute
