package regclient

import (
	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// protoToRecord maps a wire ProvisioningRecord to the monitor's internal record type
// (which embeds gen.ProvisioningRecord and drives storage + the /api JSON shape).
// Proto enums map back to the contract's string literals; absent optionals use the
// contract defaults (x86_64 / prod).
func protoToRecord(r *factoryv1.ProvisioningRecord) model.NodeRecord {
	pr := gen.ProvisioningRecord{
		ID:              gen.Uuid(r.GetId()),
		ContractVersion: int(r.GetContractVersion()),
		Lifecycle:       gen.ProvisioningRecordLifecycle(lifecycleFromProto(r.GetLifecycle())),
		OnionURL:        gen.OnionURL(r.GetOnionUrl()),
		MgmtPort:        int(r.GetMgmtPort()),
		ControlPath:     r.GetControlPath(),
		BinarySHA256:    gen.SHA256Hex(r.GetBinarySha256()),
		ManifestSHA256:  gen.SHA256Hex(r.GetManifestSha256()),
		MintedAt:        gen.Rfc3339(r.GetMintedAt()),
	}
	if r.RevokedAt != nil {
		v := gen.Rfc3339(r.GetRevokedAt())
		pr.RevokedAt = &v
	}
	if r.Arch != nil {
		a := gen.ProvisioningRecordArch(archFromProto(r.GetArch()))
		pr.Arch = &a
	}
	if r.Profile != nil {
		p := gen.ProvisioningRecordProfile(profileFromProto(r.GetProfile()))
		pr.Profile = &p
	}
	if r.Platform != nil {
		pl := gen.ProvisioningRecordPlatform(platformFromProto(r.GetPlatform()))
		pr.Platform = &pl
	}
	return model.NodeRecord{ProvisioningRecord: pr}
}

func lifecycleFromProto(l factoryv1.Lifecycle) string {
	if l == factoryv1.Lifecycle_LIFECYCLE_REVOKED {
		return "revoked"
	}
	return "active"
}

func archFromProto(a factoryv1.Arch) string {
	if a == factoryv1.Arch_ARCH_ARMV6L {
		return "armv6l"
	}
	return "x86_64"
}

func profileFromProto(p factoryv1.Profile) string {
	if p == factoryv1.Profile_PROFILE_DEBUG {
		return "debug"
	}
	return "prod"
}

func platformFromProto(_ factoryv1.Platform) string {
	return "linux"
}

// protoToRosterKind maps a pushed NodeEvent kind to the internal roster change kind. An
// unspecified kind maps to the zero value, which the apply path treats as "no delta".
func protoToRosterKind(k factoryv1.NodeEvent_Kind) model.RosterChangeKind {
	switch k {
	case factoryv1.NodeEvent_KIND_ADDED:
		return model.RosterAdded
	case factoryv1.NodeEvent_KIND_UPDATED:
		return model.RosterUpdated
	case factoryv1.NodeEvent_KIND_REMOVED:
		return model.RosterRemoved
	default:
		return 0
	}
}
