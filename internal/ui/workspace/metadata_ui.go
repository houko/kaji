package workspace

import "time"

// metadataRequestTimeout covers RPCs that may run a metadata generation turn on the daemon (five minute deadline) before they return.
const metadataRequestTimeout = 6 * time.Minute
