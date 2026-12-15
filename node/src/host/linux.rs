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

/// The effective user id of the process.
pub(super) fn user_id() -> String {
    // SAFETY: geteuid has no preconditions and cannot fail.
    unsafe { libc::geteuid() }.to_string()
}

/// The account name for the effective user id, or None when the host has no entry for it.
/// The lookup may ask a directory service, so it can block.
pub(super) fn user_name() -> Option<String> {
    let mut buf = vec![0u8; 1024];
    loop {
        // SAFETY: an all-zero passwd is a valid value for getpwuid_r to fill in.
        let mut pwd: libc::passwd = unsafe { std::mem::zeroed() };
        let mut found = std::ptr::null_mut();
        // SAFETY: pwd and buf outlive the call, and buf.len() is the buffer's real size. The
        // strings in pwd point into buf, which is owned here and not shared with other calls.
        let rc = unsafe {
            libc::getpwuid_r(
                libc::geteuid(),
                &mut pwd,
                buf.as_mut_ptr().cast(),
                buf.len(),
                &mut found,
            )
        };
        if rc == libc::ERANGE && buf.len() < 1 << 20 {
            buf.resize(buf.len() * 2, 0);
            continue;
        }
        if rc != 0 || found.is_null() || pwd.pw_name.is_null() {
            return None;
        }
        // SAFETY: on success pw_name is a NUL-terminated string inside buf, which is alive.
        let name = unsafe { std::ffi::CStr::from_ptr(pwd.pw_name) };
        return Some(name.to_string_lossy().into_owned()).filter(|n| !n.is_empty());
    }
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

    /// What `id` prints, or None when it fails: it has no name for an id without a passwd entry.
    fn id(flag: &str) -> Option<String> {
        let out = std::process::Command::new("id").arg(flag).output().ok()?;
        out.status
            .success()
            .then(|| String::from_utf8_lossy(&out.stdout).trim().to_string())
    }

    #[test]
    fn user_matches_id() {
        assert_eq!(Some(user_id()), id("-u"));
        assert_eq!(user_name(), id("-un"));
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
