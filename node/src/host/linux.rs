//! The Linux backend.

use std::os::unix::fs::PermissionsExt as _;
use std::path::{Path, PathBuf};

use sysinfo::{LoadAvg, System};

/// Creates the empty private directory for Tor's working files, in memory when the host
/// offers it.
pub fn runtime_dir(node_id: &str) -> PathBuf {
    let base = std::env::var_os("XDG_RUNTIME_DIR")
        .map(PathBuf::from)
        .filter(|p| p.is_dir())
        .or_else(|| Some(PathBuf::from("/dev/shm")).filter(|p| p.is_dir()))
        .unwrap_or_else(std::env::temp_dir);
    let dir = base.join(format!(".node-{node_id}"));
    let _ = std::fs::remove_dir_all(&dir);
    let _ = std::fs::create_dir_all(&dir);
    let _ = std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o700));
    dir
}

/// sysinfo reports zeros when it cannot read the load average.
pub(super) fn load_average() -> Option<LoadAvg> {
    std::fs::read("/proc/loadavg").ok()?;
    Some(System::load_average())
}

/// Whether a mounted device is a block device. Container layers and memory file systems
/// carry names such as overlay instead of a path.
pub(super) fn is_volume(device: &str) -> bool {
    device.starts_with("/dev/") && device != "/dev/fuse"
}

/// Whether hardware stands behind the interface. The kernel links only those to a device,
/// so loopback, bridges, veth pairs and tunnels drop out.
pub(super) fn is_hardware_interface(name: &str) -> bool {
    Path::new("/sys/class/net")
        .join(name)
        .join("device")
        .exists()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_block_devices_are_volumes() {
        assert!(is_volume("/dev/nvme0n1p3") && is_volume("/dev/mapper/luks-1"));
        for d in ["overlay", "composefs", "tmpfs", "portal", "/dev/fuse"] {
            assert!(!is_volume(d), "{d}");
        }
    }

    #[test]
    fn loopback_is_not_hardware() {
        assert!(!is_hardware_interface("lo"));
    }

    #[test]
    fn runtime_dir_is_private_and_empty() {
        let dir = runtime_dir("host-test");
        std::fs::write(dir.join("stale"), "x").unwrap();
        let dir = runtime_dir("host-test");
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 0);
        let mode = std::fs::metadata(&dir).unwrap().permissions().mode();
        assert_eq!(mode & 0o777, 0o700);
        std::fs::remove_dir_all(dir).unwrap();
    }
}
