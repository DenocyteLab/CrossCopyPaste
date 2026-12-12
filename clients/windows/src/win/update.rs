//! Installing an update (crate::update downloads and checks it). The
//! installer, run silently, closes this app by its tray window, upgrades it
//! in place keeping its choices and settings, and starts it again
//! (installer.nsi). Per-user, so there's no administrator prompt.

use super::util::{self, wide};
use ring::rand::{SecureRandom, SystemRandom};
use std::fs;
use std::os::windows::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::ptr;
use windows_sys::Win32::System::Registry::{HKEY_CURRENT_USER, RRF_RT_REG_SZ, RegGetValueW};
use windows_sys::Win32::System::Threading::{CREATE_NEW_PROCESS_GROUP, DETACHED_PROCESS};

/// The app's entry under Settings > Apps, which the installer writes
/// (installer.nsi's UNINST_KEY): InstallLocation says where it installed it.
const UNINSTALL_KEY: &str = r"Software\Microsoft\Windows\CurrentVersion\Uninstall\CrossCopyPaste";

/// The folders in %TEMP% that updates are downloaded to: this, then random hex.
const FOLDER_PREFIX: &str = "CrossCopyPaste-update-";

/// Whether this copy is the installed one, which the installer can update;
/// any other is portable. Both paths are made full first (long names, links
/// followed), so they compare as Windows sees them.
pub fn is_installed() -> bool {
    let full = |p: &Path| fs::canonicalize(p).unwrap_or_else(|_| p.to_path_buf()).display().to_string();
    let exe = full(&util::exe_path());
    let location = install_location().map(|l| full(Path::new(&l)));
    crate::update::is_installed(&exe, location.as_deref())
}

/// Where the installer put the app, if it did.
fn install_location() -> Option<String> {
    let (key, name) = (wide(UNINSTALL_KEY), wide("InstallLocation"));
    let mut buf = vec![0u16; 2048];
    let mut bytes = (buf.len() * 2) as u32;
    let found = unsafe { RegGetValueW(HKEY_CURRENT_USER, key.as_ptr(), name.as_ptr(), RRF_RT_REG_SZ, ptr::null_mut(), buf.as_mut_ptr().cast(), &mut bytes) };
    if found != 0 {
        return None;
    }
    let len = buf.iter().position(|&c| c == 0).unwrap_or(buf.len());
    Some(String::from_utf16_lossy(&buf[..len]))
}

/// A new, empty folder in %TEMP% to download the installer to. Made here, so
/// nothing else is in it: an installer loads some DLLs from its own folder.
pub fn fresh_folder() -> Result<PathBuf, String> {
    let mut random = [0u8; 8];
    SystemRandom::new().fill(&mut random).map_err(|_| "Windows didn't give this app any randomness.".to_string())?;
    let name: String = random.iter().map(|b| format!("{b:02x}")).collect();
    let folder = std::env::temp_dir().join(format!("{FOLDER_PREFIX}{name}"));
    fs::create_dir(&folder).map_err(|e| format!("Couldn't make a folder for the download: {e}."))?;
    Ok(folder)
}

/// Deletes a download's folder (it didn't work out, or it's an old one).
pub fn remove_folder(folder: &Path) {
    let _ = fs::remove_dir_all(folder);
}

/// The folders earlier updates were downloaded to: the installer that ran
/// from one can't delete it, so the app does once it's been updated. One
/// still in use stays, until next time.
pub fn remove_leftovers() {
    let Ok(entries) = fs::read_dir(std::env::temp_dir()) else { return };
    for entry in entries.flatten() {
        // A real folder only: not a link to one somewhere else.
        if entry.file_name().to_string_lossy().starts_with(FOLDER_PREFIX) && entry.file_type().is_ok_and(|t| t.is_dir()) {
            remove_folder(&entry.path());
        }
    }
}

/// Starts the installer silently (/S), on its own, so it carries on once it
/// has closed this app: then it upgrades it and starts it again ("A silent
/// upgrade restarts the app", installer.nsi).
pub fn run_installer(installer: &Path) -> Result<(), String> {
    let folder = installer.parent().unwrap_or(installer);
    Command::new(installer)
        .arg("/S")
        .current_dir(folder)
        .creation_flags(DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .map(drop)
        .map_err(|e| format!("Couldn't start the installer: {e}."))
}
