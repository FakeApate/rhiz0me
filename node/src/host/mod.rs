//! Typed facts about the host. `sysinfo` supplies the values on every platform; one backend
//! module per operating system holds what the crate does not cover.

use std::sync::mpsc::{self, Receiver, TryRecvError};
use std::sync::{LazyLock, Mutex, Once, OnceLock, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use serde::Serialize;
use sysinfo::{
    Components, DiskKind, Disks, MINIMUM_CPU_UPDATE_INTERVAL, Motherboard, Networks, Product,
    System,
};

#[cfg(target_os = "linux")]
mod linux;
#[cfg(target_os = "linux")]
use linux as backend;

#[cfg(not(target_os = "linux"))]
compile_error!("no host backend for this target: add a module to src/host");

pub use backend::runtime_dir;

/// Host values that change. A value the host cannot supply is left out.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Stats {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub uptime_s: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub cpu_used_pct: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub load1: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub load5: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub load15: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mem_total_bytes: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mem_used_bytes: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub swap_total_bytes: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub swap_used_bytes: Option<u64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub temperatures: Vec<Temperature>,
}

/// One temperature sensor.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Temperature {
    pub label: String,
    pub celsius: f64,
}

/// Host values that rarely change. A value the host cannot supply is left out.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Inventory {
    pub os: Os,
    pub cpu: Cpu,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mem_total_bytes: Option<u64>,
    pub mainboard: Board,
    pub product: Board,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub disks: Vec<Disk>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub interfaces: Vec<Interface>,
}

/// The operating system.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Os {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub kernel: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub arch: Option<String>,
}

/// The processor. `cores` are physical, `threads` are logical.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Cpu {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub cores: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub threads: Option<u64>,
}

/// The identity of a mainboard or of the whole product.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Board {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub vendor: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub serial: Option<String>,
}

/// One block device that holds a mounted file system.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Disk {
    pub device: String,
    pub mount_point: String,
    pub file_system: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub kind: Option<String>,
    pub removable: bool,
    pub total_bytes: u64,
    pub available_bytes: u64,
}

/// One hardware network interface.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Interface {
    pub name: String,
    pub mac: String,
}

/// How long a response waits for hardware that may not answer.
const READ_TIMEOUT: Duration = Duration::from_secs(2);

static TEMPERATURES: Guarded<Vec<Temperature>> = Guarded::new(temperatures, READ_TIMEOUT);
static DISKS: Guarded<Vec<Disk>> = Guarded::new(disks, READ_TIMEOUT);

/// A read that can hang in the kernel: a faulty sensor or a dead mount. A hung read cannot be
/// cancelled, so it runs on its own thread, and no other one starts until it ends.
struct Guarded<T> {
    read: fn() -> T,
    timeout: Duration,
    pending: Mutex<Option<Receiver<T>>>,
}

impl<T: Send + 'static> Guarded<T> {
    const fn new(read: fn() -> T, timeout: Duration) -> Self {
        Self {
            read,
            timeout,
            pending: Mutex::new(None),
        }
    }

    /// Returns a fresh value, or None when the read does not end in time.
    fn read(&self) -> Option<T> {
        let mut pending = self.pending.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(rx) = pending.as_ref()
            && matches!(rx.try_recv(), Err(TryRecvError::Empty))
        {
            return None;
        }
        *pending = None;
        let (tx, rx) = mpsc::sync_channel(1);
        let read = self.read;
        thread::Builder::new().spawn(move || tx.send(read())).ok()?;
        let value = rx.recv_timeout(self.timeout).ok();
        if value.is_none() {
            *pending = Some(rx);
        }
        value
    }
}

static USER: Resolved = Resolved::new(backend::user_name, backend::user_id);

/// Starts looking up the account name the node runs as, on a thread of its own.
pub fn resolve_user() {
    USER.start();
}

/// The account the node runs as. It never waits: until the name is known, or when the host
/// has none, it is the numeric user id.
pub fn user() -> String {
    USER.get()
}

/// A value whose lookup can block, read once on its own thread. Callers get the fallback until
/// it arrives.
struct Resolved {
    lookup: fn() -> Option<String>,
    fallback: fn() -> String,
    started: Once,
    value: OnceLock<String>,
}

impl Resolved {
    const fn new(lookup: fn() -> Option<String>, fallback: fn() -> String) -> Self {
        Self {
            lookup,
            fallback,
            started: Once::new(),
            value: OnceLock::new(),
        }
    }

    fn start(&'static self) {
        self.started.call_once(|| {
            // A failed spawn leaves the fallback in place, which is also correct.
            let _ = thread::Builder::new().spawn(move || {
                if let Some(v) = (self.lookup)() {
                    let _ = self.value.set(v);
                }
            });
        });
    }

    fn get(&'static self) -> String {
        self.start();
        self.value.get().cloned().unwrap_or_else(self.fallback)
    }
}

static SAMPLER: LazyLock<Mutex<Sampler>> = LazyLock::new(|| Mutex::new(Sampler::new()));

/// CPU use compares two samples, so the sampler lives as long as the process.
struct Sampler {
    sys: System,
    last: Option<Instant>,
    cpu: Option<f64>,
}

impl Sampler {
    fn new() -> Self {
        Self {
            sys: System::new(),
            last: None,
            cpu: None,
        }
    }

    /// CPU use since the previous sample. The first sample has no previous one: sysinfo
    /// then reports the average since boot, which is not the current use.
    fn cpu_used_pct(&mut self) -> Option<f64> {
        match self.last {
            Some(t) if t.elapsed() < MINIMUM_CPU_UPDATE_INTERVAL => return self.cpu,
            Some(_) => {
                self.sys.refresh_cpu_usage();
                self.cpu = cpu_use(&self.sys);
            }
            None => self.sys.refresh_cpu_usage(),
        }
        self.last = Some(Instant::now());
        self.cpu
    }
}

/// sysinfo reports 0 when it cannot read the CPU times, and then lists no CPU either.
fn cpu_use(sys: &System) -> Option<f64> {
    if sys.cpus().is_empty() {
        return None;
    }
    finite(sys.global_cpu_usage()).map(|v| v.clamp(0.0, 100.0))
}

/// Reads the values that change.
pub fn stats() -> Stats {
    let temperatures = TEMPERATURES.read().unwrap_or_default();
    let mut sampler = SAMPLER.lock().unwrap_or_else(PoisonError::into_inner);
    let cpu_used_pct = sampler.cpu_used_pct();
    let sys = &mut sampler.sys;
    sys.refresh_memory();
    let mem_total_bytes = non_zero(sys.total_memory());
    let with_mem = |v: u64| mem_total_bytes.map(|_| v);
    let load = backend::load_average();
    Stats {
        uptime_s: non_zero(System::uptime()),
        cpu_used_pct,
        load1: load.as_ref().map(|l| l.one),
        load5: load.as_ref().map(|l| l.five),
        load15: load.as_ref().map(|l| l.fifteen),
        mem_total_bytes,
        mem_used_bytes: with_mem(sys.used_memory()),
        swap_total_bytes: with_mem(sys.total_swap()),
        swap_used_bytes: with_mem(sys.used_swap()),
        temperatures,
    }
}

/// Reads the values that rarely change.
pub fn inventory() -> Inventory {
    let mut sys = System::new();
    sys.refresh_memory();
    sys.refresh_cpu_usage(); // also fills the CPU list
    let board = Motherboard::new();
    let board = board.as_ref();
    Inventory {
        os: Os {
            name: text(System::name()),
            version: text(System::os_version()),
            kernel: text(System::kernel_version()),
            arch: text(Some(System::cpu_arch())),
        },
        cpu: Cpu {
            model: text(sys.cpus().first().map(|c| c.brand().to_string())),
            cores: System::physical_core_count().and_then(|n| non_zero(n as u64)),
            threads: non_zero(sys.cpus().len() as u64),
        },
        mem_total_bytes: non_zero(sys.total_memory()),
        mainboard: Board {
            vendor: text(board.and_then(Motherboard::vendor_name)),
            name: text(board.and_then(Motherboard::name)),
            version: text(board.and_then(Motherboard::version)),
            serial: text(board.and_then(Motherboard::serial_number)),
        },
        product: Board {
            vendor: text(Product::vendor_name()),
            name: text(Product::name()),
            version: text(Product::version()),
            serial: text(Product::serial_number()),
        },
        disks: DISKS.read().unwrap_or_default(),
        interfaces: interfaces(),
    }
}

fn temperatures() -> Vec<Temperature> {
    let mut out: Vec<_> = Components::new_with_refreshed_list()
        .iter()
        .filter_map(|c| {
            Some(Temperature {
                label: c.label().to_string(),
                celsius: finite(c.temperature()?)?,
            })
        })
        .collect();
    out.sort_by(|a, b| a.label.cmp(&b.label));
    out
}

fn disks() -> Vec<Disk> {
    let found = Disks::new_with_refreshed_list();
    volumes(
        found
            .iter()
            .map(|d| Disk {
                device: d.name().to_string_lossy().into_owned(),
                mount_point: d.mount_point().to_string_lossy().into_owned(),
                file_system: d.file_system().to_string_lossy().into_owned(),
                kind: match d.kind() {
                    DiskKind::SSD => Some("ssd".to_string()),
                    DiskKind::HDD => Some("hdd".to_string()),
                    DiskKind::Unknown(_) => None,
                },
                removable: d.is_removable(),
                total_bytes: d.total_space(),
                available_bytes: d.available_space(),
            })
            .collect(),
    )
}

/// Keeps one entry per block device: a device mounted several times (subvolumes, bind
/// mounts) is listed once, at its shortest mount point. A size of 0 means the mount could not
/// be read.
fn volumes(mut found: Vec<Disk>) -> Vec<Disk> {
    found.retain(|d| d.total_bytes > 0 && backend::is_volume(&d.device));
    found.sort_by(|a, b| {
        (&a.device, a.mount_point.len(), &a.mount_point).cmp(&(
            &b.device,
            b.mount_point.len(),
            &b.mount_point,
        ))
    });
    found.dedup_by(|a, b| a.device == b.device);
    found
}

fn interfaces() -> Vec<Interface> {
    let mut out: Vec<_> = Networks::new_with_refreshed_list()
        .iter()
        .filter(|(name, _)| backend::is_hardware_interface(name))
        .map(|(name, data)| Interface {
            name: name.clone(),
            mac: data.mac_address().to_string(),
        })
        .collect();
    out.sort_by(|a, b| a.name.cmp(&b.name));
    out
}

/// What firmware vendors leave in fields they did not fill, in lower case.
const PLACEHOLDERS: &[&str] = &[
    "to be filled by o.e.m.",
    "default string",
    "not specified",
    "none",
    "system manufacturer",
    "system product name",
    "system version",
    "system serial number",
];

/// Trims s and drops it when it says nothing. Device tree strings end in NUL.
fn text(s: Option<String>) -> Option<String> {
    let s = s?;
    let s = s.trim_matches(|c: char| c.is_whitespace() || c == '\0');
    if s.is_empty() || PLACEHOLDERS.contains(&s.to_ascii_lowercase().as_str()) {
        return None;
    }
    Some(s.to_string())
}

/// sysinfo reports a failed read of memory, uptime or a core count as zero.
fn non_zero(v: u64) -> Option<u64> {
    (v > 0).then_some(v)
}

/// Rounds to one decimal. JSON has no NaN, serde would write null.
fn finite(v: f32) -> Option<f64> {
    v.is_finite().then(|| (f64::from(v) * 10.0).round() / 10.0)
}

#[cfg(test)]
mod tests {
    use std::sync::atomic::{AtomicU32, Ordering};

    use super::*;

    #[test]
    fn cpu_needs_two_samples() {
        let mut s = Sampler::new();
        assert_eq!(s.cpu_used_pct(), None);
        assert_eq!(s.cpu_used_pct(), None); // within MINIMUM_CPU_UPDATE_INTERVAL
        std::thread::sleep(MINIMUM_CPU_UPDATE_INTERVAL + Duration::from_millis(50));
        let pct = s.cpu_used_pct().expect("second sample");
        assert!((0.0..=100.0).contains(&pct));
        assert_eq!(s.cpu_used_pct(), Some(pct)); // too soon: the last value again
    }

    #[test]
    fn unreadable_cpu_use_is_left_out() {
        // A System without CPUs is what a failed read leaves behind.
        assert_eq!(cpu_use(&System::new()), None);
    }

    #[test]
    fn a_stuck_read_is_left_out_and_not_repeated() {
        static READS: AtomicU32 = AtomicU32::new(0);
        static RELEASE: Mutex<()> = Mutex::new(());
        fn stuck() -> u32 {
            let n = READS.fetch_add(1, Ordering::SeqCst) + 1;
            drop(RELEASE.lock());
            n
        }
        let held = RELEASE.lock().unwrap();
        let guard = Guarded::new(stuck, Duration::from_millis(50));
        assert_eq!(guard.read(), None);
        let start = Instant::now();
        assert_eq!(guard.read(), None);
        assert!(start.elapsed() < Duration::from_millis(40), "waits again");
        assert_eq!(READS.load(Ordering::SeqCst), 1, "starts a second read");

        drop(held);
        let deadline = Instant::now() + Duration::from_secs(5);
        let fresh = loop {
            match guard.read() {
                Some(n) => break n,
                None => assert!(Instant::now() < deadline, "never recovers"),
            }
        };
        assert!(fresh > 1, "returns the late value");
    }

    #[test]
    fn the_name_lookup_never_holds_up_a_caller() {
        static RELEASE: Mutex<()> = Mutex::new(());
        static NAME: Resolved = Resolved::new(
            || {
                drop(RELEASE.lock());
                Some("node".to_string())
            },
            || "1000".to_string(),
        );
        let held = RELEASE.lock().unwrap();
        let start = Instant::now();
        assert_eq!(NAME.get(), "1000");
        assert_eq!(NAME.get(), "1000");
        assert!(
            start.elapsed() < Duration::from_millis(100),
            "waits for the lookup"
        );

        drop(held);
        let deadline = Instant::now() + Duration::from_secs(5);
        while NAME.get() != "node" {
            assert!(Instant::now() < deadline, "never takes the name");
            thread::yield_now();
        }
    }

    #[test]
    fn a_failed_lookup_keeps_the_id() {
        static NAME: Resolved = Resolved::new(|| None, || "1000".to_string());
        NAME.start();
        thread::sleep(Duration::from_millis(50));
        assert_eq!(NAME.get(), "1000");
    }

    #[test]
    fn text_drops_placeholders() {
        for s in [
            "",
            "  ",
            "\0",
            "To Be Filled By O.E.M.",
            "Default string",
            "Not Specified",
            "None",
            "System manufacturer",
            "System Product Name",
            "System Version",
            "System Serial Number",
        ] {
            assert_eq!(text(Some(s.into())), None, "{s:?}");
        }
        assert_eq!(text(Some(" X570 \n".into())).as_deref(), Some("X570"));
        assert_eq!(text(None), None);
    }

    #[test]
    fn one_disk_per_device() {
        let d = |device: &str, mount: &str| Disk {
            device: device.into(),
            mount_point: mount.into(),
            total_bytes: 1,
            ..Default::default()
        };
        let unreadable = |device: &str, mount: &str| Disk {
            total_bytes: 0,
            ..d(device, mount)
        };
        let got = volumes(vec![
            unreadable("/dev/sda2", "/a"),
            unreadable("/dev/sdb1", "/run/media/other/usb"),
            d("/dev/sda2", "/var/home"),
            d("overlay", "/"),
            d("/dev/sda2", "/var"),
            d("/dev/sda1", "/boot"),
        ]);
        let pairs: Vec<_> = got
            .iter()
            .map(|d| (d.device.as_str(), d.mount_point.as_str()))
            .collect();
        assert_eq!(pairs, [("/dev/sda1", "/boot"), ("/dev/sda2", "/var")]);
    }

    #[test]
    fn absent_values_are_left_out() {
        assert_eq!(
            serde_json::to_value(Stats::default()).unwrap(),
            serde_json::json!({})
        );
    }

    #[test]
    fn this_host_reports_the_basics() {
        let s = stats();
        assert!(s.uptime_s.unwrap() > 0 && s.mem_total_bytes.unwrap() > 0);
        let i = inventory();
        assert!(i.cpu.threads.unwrap() > 0 && i.os.kernel.is_some());
    }
}
