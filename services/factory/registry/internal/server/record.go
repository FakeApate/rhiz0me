package server

import (
	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/contract"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
)

// contractVersion is the seam contract major the factory advertises, sourced from the
// shared contract package so the factory and monitor never drift. The monitor rejects a
// newer major.
const contractVersion int32 = contract.Version

// mgmtPort is the node's fixed management virtual port (must match the node's MGMT_PORT).
const mgmtPort = 80

func lifecycleToProto(s string) factoryv1.Lifecycle {
	switch s {
	case model.LifecycleRevoked:
		return factoryv1.Lifecycle_LIFECYCLE_REVOKED
	default:
		return factoryv1.Lifecycle_LIFECYCLE_ACTIVE
	}
}

func profileToProto(s string) factoryv1.Profile {
	if s == "debug" {
		return factoryv1.Profile_PROFILE_DEBUG
	}
	return factoryv1.Profile_PROFILE_PROD
}

func archToProto(s string) factoryv1.Arch {
	if s == "armv6l" {
		return factoryv1.Arch_ARCH_ARMV6L
	}
	return factoryv1.Arch_ARCH_X86_64
}

func platformToProto(_ string) factoryv1.Platform {
	return factoryv1.Platform_PLATFORM_LINUX
}
