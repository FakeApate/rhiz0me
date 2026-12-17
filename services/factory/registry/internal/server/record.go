package server

import "github.com/fakeapate/rhiz0me/services/contract"

// contractVersion is the seam contract major the factory advertises, sourced from the
// shared contract package so the factory and monitor never drift. The monitor rejects a
// newer major.
const contractVersion int32 = contract.Version

// mgmtPort is the node's fixed management virtual port (must match the node's MGMT_PORT).
const mgmtPort = 80
