// Hand-maintained. The typed seam contract is factory.v1.ProvisioningRecord
// (contracts/proto); this is the JSON form the monitor mirrors and serves on its REST
// surface. Keep the two in step.

package gen

// A Tor v3 onion service address: 56 base32 characters followed by ".onion".
type OnionURL string

// The non-secret unit of handoff across the Factory->Operation seam, returned by
// the registry's GET /nodes and GET /nodes/{id} and mirrored into the monitor's
// monitor.db. Composed at serve time from the node's store row plus its
// integrity-verified manifest. Immutable except for `lifecycle` (and the
// `revoked_at` it stamps). No credential ever appears here; auth_private travels
// by the shared vault, never the API.
type ProvisioningRecord struct {
	// Target architecture of the node, read from its integrity-verified manifest (the
	// value `uname -m` reports on the target). "x86_64" is the amd64 musl build;
	// "armv6l" is the ARMv6 hard-float musl build (Raspberry Pi Zero/1).
	// Additive/optional (contract v2): an absent arch is treated as "x86_64".
	Arch *ProvisioningRecordArch `json:"arch,omitempty"`

	// SHA-256 of the node binary, certified by the manifest. Extends the integrity
	// chain across the seam.
	BinarySHA256 SHA256Hex `json:"binary_sha256"`

	// Seam contract version. The monitor rejects a record whose major version it does
	// not understand (fail closed). The version itself lives in services/contract.
	ContractVersion int `json:"contract_version"`

	// The control path on mgmt_port, equal to "/" + id. Published explicitly so the
	// monitor never re-implements the path convention; it reaches the control plane
	// at http://<onion_url>:<mgmt_port><control_path>.
	ControlPath string `json:"control_path"`

	// NODE_ID. Stable for the life of the node; identity never changes.
	ID Uuid `json:"id"`

	// The one mutable field. `active`: monitored; credential present in the vault.
	// `revoked`: soft-revoke; the monitor stops monitoring and the Tor client drops the
	// node's credential (a <id>.revoked marker in the vault), but the row is kept so the
	// state change and audit log propagate.
	Lifecycle ProvisioningRecordLifecycle `json:"lifecycle"`

	// The Factory trust anchor (from the trust DB): SHA-256 of the node's
	// manifest.json. Lets Operation independently verify the artifact the Factory
	// built.
	ManifestSHA256 SHA256Hex `json:"manifest_sha256"`

	// The onion virtual port the HTTP control plane is on (the node's fixed
	// MGMT_PORT, currently 80). Other onion ports are the node's raw-TCP proxy routes
	// and are not part of this seam.
	MgmtPort int `json:"mgmt_port"`

	// When the node was minted.
	MintedAt Rfc3339 `json:"minted_at"`

	// The node's v3 onion service address.
	OnionURL OnionURL `json:"onion_url"`

	// Build profile of the node, read from its integrity-verified manifest. "prod" is
	// the hardened, silent, stripped release; "debug" is the observable build
	// (tracing logs, unstripped). Additive/optional (contract v2): an absent profile
	// is treated as "prod".
	Profile *ProvisioningRecordProfile `json:"profile,omitempty"`

	// Target OS the node was compiled for, read from its integrity-verified manifest.
	// Additive/optional (contract v2): an absent platform is treated as "linux".
	Platform *ProvisioningRecordPlatform `json:"platform,omitempty"`

	// When the node was revoked. Present only once lifecycle is `revoked` (omitted
	// otherwise).
	RevokedAt *Rfc3339 `json:"revoked_at,omitempty"`
}

type ProvisioningRecordArch string

const ProvisioningRecordArchArmv6L ProvisioningRecordArch = "armv6l"
const ProvisioningRecordArchX8664 ProvisioningRecordArch = "x86_64"

type ProvisioningRecordLifecycle string

const ProvisioningRecordLifecycleActive ProvisioningRecordLifecycle = "active"
const ProvisioningRecordLifecycleRevoked ProvisioningRecordLifecycle = "revoked"

type ProvisioningRecordPlatform string

const ProvisioningRecordPlatformLinux ProvisioningRecordPlatform = "linux"
const ProvisioningRecordPlatformWindows ProvisioningRecordPlatform = "windows"

type ProvisioningRecordProfile string

const ProvisioningRecordProfileDebug ProvisioningRecordProfile = "debug"
const ProvisioningRecordProfileProd ProvisioningRecordProfile = "prod"

// An instant in time, RFC 3339 / ISO 8601 (e.g. 2026-06-01T12:00:00Z).
type Rfc3339 string

// A SHA-256 digest as 64 lowercase hex characters.
type SHA256Hex string

// A node identity (NODE_ID): a UUID, stable for the life of the node.
type Uuid string
