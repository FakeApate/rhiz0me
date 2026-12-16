//! The Linux backend.

use std::fs::File;
use std::io;
use std::os::unix::fs::PermissionsExt as _;
use std::path::{Path, PathBuf};

use sysinfo::{LoadAvg, System};

/// Creates the empty private directory for Tor's working files, in memory when the host
/// offers it.
///
/// It fails while another instance of this node runs: both would share the directory and the
/// onion address. The returned file holds that lock until it is dropped. It lies beside the
/// directory, which each start deletes.
pub fn runtime_dir(node_id: &str) -> io::Result<(PathBuf, File)> {
    let base = std::env::var_os("XDG_RUNTIME_DIR")
        .map(PathBuf::from)
        .filter(|p| p.is_dir())
        .or_else(|| Some(PathBuf::from("/dev/shm")).filter(|p| p.is_dir()))
        .unwrap_or_else(std::env::temp_dir);
    let lock = File::create(base.join(format!(".node-{node_id}.lock")))?;
    lock.try_lock()
        .map_err(|e| io::Error::other(format!("another instance of this node may run: {e}")))?;
    let dir = base.join(format!(".node-{node_id}"));
    let _ = std::fs::remove_dir_all(&dir);
    let _ = std::fs::create_dir_all(&dir);
    let _ = std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o700));
    Ok((dir, lock))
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
        let (dir, lock) = runtime_dir("host-test").unwrap();
        std::fs::write(dir.join("stale"), "x").unwrap();
        lock.unlock().unwrap(); // not drop: the child of another test may hold a copy
        let (dir, _lock) = runtime_dir("host-test").unwrap();
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 0);
        let mode = std::fs::metadata(&dir).unwrap().permissions().mode();
        assert_eq!(mode & 0o777, 0o700);
        std::fs::remove_dir_all(&dir).unwrap();
        std::fs::remove_file(dir.with_extension("lock")).unwrap();
    }

    #[test]
    fn a_second_instance_is_refused_and_leaves_the_first_alone() {
        let (dir, lock) = runtime_dir("lock-test").unwrap();
        std::fs::write(dir.join("state"), "x").unwrap();
        assert!(runtime_dir("lock-test").is_err(), "two instances run");
        assert!(
            dir.join("state").exists(),
            "the running node lost its files"
        );
        assert!(
            runtime_dir("lock-test-other").is_ok(),
            "blocks another node"
        );

        lock.unlock().unwrap(); // not drop: the child of another test may hold a copy
        assert!(
            runtime_dir("lock-test").is_ok(),
            "a stopped node cannot restart"
        );
        for id in ["lock-test", "lock-test-other"] {
            let dir = dir.with_file_name(format!(".node-{id}"));
            std::fs::remove_dir_all(&dir).unwrap();
            std::fs::remove_file(dir.with_extension("lock")).unwrap();
        }
    }
}
