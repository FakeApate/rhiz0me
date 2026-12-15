package model

import "errors"

// ErrNoInventory means the node's binary has no inventory endpoint.
var ErrNoInventory = errors.New("this node serves no hardware inventory: mint it again to get one")

// HostInventory is the node's GET /<id>/inventory response: host values that rarely change.
// An empty string or a nil field is a value the host cannot supply.
type HostInventory struct {
	OS            HostOS          `json:"os"`
	CPU           HostCPU         `json:"cpu"`
	MemTotalBytes *uint64         `json:"mem_total_bytes,omitempty"`
	Mainboard     HostBoard       `json:"mainboard"`
	Product       HostBoard       `json:"product"`
	Disks         []HostDisk      `json:"disks,omitempty"`
	Interfaces    []HostInterface `json:"interfaces,omitempty"`
}

// HostOS is the operating system.
type HostOS struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Kernel  string `json:"kernel,omitempty"`
	Arch    string `json:"arch,omitempty"`
}

// HostCPU is the processor. Cores are physical, threads are logical.
type HostCPU struct {
	Model   string  `json:"model,omitempty"`
	Cores   *uint64 `json:"cores,omitempty"`
	Threads *uint64 `json:"threads,omitempty"`
}

// HostBoard identifies a mainboard or the whole product.
type HostBoard struct {
	Vendor  string `json:"vendor,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Serial  string `json:"serial,omitempty"`
}

// HostDisk is one block device that holds a mounted file system.
type HostDisk struct {
	Device         string `json:"device"`
	MountPoint     string `json:"mount_point"`
	FileSystem     string `json:"file_system"`
	Kind           string `json:"kind,omitempty"`
	Removable      bool   `json:"removable"`
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// HostInterface is one hardware network interface.
type HostInterface struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
}
