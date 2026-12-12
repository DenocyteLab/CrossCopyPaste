//! Updates (docs/protocol.md, Update notices): the server's GET /api/status
//! says the newest version, and only a version; its files are that GitHub
//! release's. Nothing downloaded runs before it's checked against the
//! release's SHA256SUMS.txt, and that against SHA256SUMS.txt.sig, signed with
//! a release key, as `ccopy update` does (clients/cli/update.go).

use ring::digest::{Context, SHA256};
use ring::signature::{ED25519, UnparsedPublicKey};
use std::fs::{self, File};
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::Duration;
use ureq::tls::{RootCerts, TlsConfig};

/// Where every release's files are. The address is made here from the
/// version: never one a server gave.
const RELEASES: &str = "https://github.com/DenocyteLab/CrossCopyPaste/releases/download";

/// The keys a release may be signed with (base64, the raw 32 bytes): the one
/// in use, and a second one made and kept offline apart from it, for when that
/// one is lost or leaked. Their private halves are kept outside GitHub
/// (scripts/publish-release.sh), so getting into the project's GitHub isn't
/// enough to pass off another app.
const RELEASE_KEYS: [&str; 2] = ["/SOaQDVUDh3VcKMhmATF6w+JFToIblsy0Mca8txfMuk=", "AiZKsSnNsrkdINer2PndokDZVP//n1b3+o/qQ5IBqMU="];

/// The most each file may be: the installer is a few MB, the checksums a few
/// lines, the signature one.
const MAX_INSTALLER: u64 = 64 << 20;
const MAX_SUMS: u64 = 1 << 20;
const MAX_SIG: u64 = 1 << 10;

/// The portable app's file in a release.
pub const PORTABLE: &str = "crosscopypaste.exe";

/// The installer's file in a release, like CrossCopyPaste-Setup-v0.5.9.exe.
pub fn installer_name(version: &str) -> String {
    format!("CrossCopyPaste-Setup-v{version}.exe")
}

/// A file of release `version`, on GitHub.
pub fn file_url(version: &str, file: &str) -> String {
    format!("{RELEASES}/v{version}/{file}")
}

/// A release's version, like "0.5.9": three numbers and nothing else, so it's
/// safe in an address.
pub fn parse_version(s: &str) -> Option<[u32; 3]> {
    let mut v = [0; 3];
    let mut parts = s.split('.');
    for n in v.iter_mut() {
        let p = parts.next()?;
        if p.is_empty() || p.len() > 9 || !p.bytes().all(|b| b.is_ascii_digit()) {
            return None;
        }
        *n = p.parse().ok()?;
    }
    parts.next().is_none().then_some(v)
}

/// Whether version `a` is later than `b`. One that isn't a release number is
/// never newer; `b` that isn't one (a development build) is older than any.
pub fn newer(a: &str, b: &str) -> bool {
    match (parse_version(a), parse_version(b)) {
        (None, _) => false,
        (Some(_), None) => true,
        (Some(a), Some(b)) => a > b,
    }
}

/// `app`'s newest version in GET /api/status's answer ("apps"), if it says
/// one that's a release number.
pub fn newest_in_status(body: &[u8], app: &str) -> Option<String> {
    let status: serde_json::Value = serde_json::from_slice(body).ok()?;
    let version = status.get("apps")?.get(app)?.as_str()?;
    parse_version(version).map(|_| version.to_string())
}

/// The release keys, decoded.
fn release_keys() -> Vec<Vec<u8>> {
    RELEASE_KEYS.iter().filter_map(|k| crate::b64::decode(k)).collect()
}

/// Whether `sig` (SHA256SUMS.txt.sig: base64) is one of `keys`' Ed25519
/// signature of "Cross Copy Paste release v<version>", a newline, then `sums`
/// exactly as downloaded. The version goes with the sums, so an older
/// release's can't pass for a newer one's.
pub fn signed(keys: &[Vec<u8>], version: &str, sums: &[u8], sig: &[u8]) -> bool {
    let Some(raw) = std::str::from_utf8(sig).ok().and_then(|s| crate::b64::decode(s.trim())) else { return false };
    let mut message = format!("Cross Copy Paste release v{version}\n").into_bytes();
    message.extend_from_slice(sums);
    keys.iter().any(|key| key.len() == 32 && UnparsedPublicKey::new(&ED25519, key).verify(&message, &raw).is_ok())
}

/// `name`'s SHA-256 in SHA256SUMS.txt, which is `sha256sum`'s output: 64 hex
/// digits, spaces, a * if it was read as binary, the name.
pub fn checksum(sums: &[u8], name: &str) -> Option<[u8; 32]> {
    let text = std::str::from_utf8(sums).ok()?;
    text.lines().find_map(|line| {
        let mut fields = line.split_whitespace();
        let (hex, file) = (fields.next()?, fields.next()?);
        if fields.next().is_some() || file.strip_prefix('*').unwrap_or(file) != name {
            return None;
        }
        unhex(hex)
    })
}

fn unhex(hex: &str) -> Option<[u8; 32]> {
    if hex.len() != 64 || !hex.bytes().all(|b| b.is_ascii_hexdigit()) {
        return None;
    }
    let mut out = [0; 32];
    for (byte, pair) in out.iter_mut().zip(hex.as_bytes().chunks(2)) {
        *byte = u8::from_str_radix(std::str::from_utf8(pair).ok()?, 16).ok()?;
    }
    Some(out)
}

/// Whether the app running from `exe` is the installed copy: in the folder
/// the installer wrote down as InstallLocation (installer.nsi). Any other copy
/// is portable, even one with the same name, and is updated by hand.
pub fn is_installed(exe: &str, install_location: Option<&str>) -> bool {
    let Some(location) = install_location.map(folder_key).filter(|l| !l.is_empty()) else { return false };
    let exe = exe.replace('/', "\\");
    exe.rsplit_once('\\').is_some_and(|(folder, _)| folder_key(folder) == location)
}

/// A folder as Windows compares them: in any case, without quotes, the \\?\
/// in front or a backslash at the end.
fn folder_key(path: &str) -> String {
    let path = path.trim().trim_matches('"').replace('/', "\\");
    let path = path.strip_prefix(r"\\?\").unwrap_or(&path);
    path.trim_end_matches('\\').to_lowercase()
}

/// Release files come from GitHub only, however it redirects (to its own
/// githubusercontent.com hosts, for the files themselves).
fn from_github(url: &str) -> bool {
    let Ok(uri) = url.parse::<ureq::http::Uri>() else { return false };
    let host = uri.host().unwrap_or_default().to_ascii_lowercase();
    uri.scheme_str() == Some("https") && (host == "github.com" || host.ends_with(".githubusercontent.com"))
}

fn agent() -> ureq::Agent {
    // Redirects are followed by `get`, which checks where each goes. 10
    // minutes in all: the installer on a slow connection.
    ureq::Agent::new_with_config(
        ureq::Agent::config_builder()
            .tls_config(TlsConfig::builder().root_certs(RootCerts::PlatformVerifier).build())
            .https_only(true)
            .http_status_as_error(false)
            .proxy(None)
            .max_redirects(0)
            .timeout_connect(Some(Duration::from_secs(8)))
            .timeout_global(Some(Duration::from_secs(600)))
            .user_agent(concat!("CrossCopyPaste-Windows/", env!("CARGO_PKG_VERSION")))
            .build(),
    )
}

/// GETs a release file: its answer once it's 200, after GitHub's redirects.
fn get(agent: &ureq::Agent, url: &str) -> Result<ureq::http::Response<ureq::Body>, String> {
    let mut url = url.to_string();
    for _ in 0..5 {
        if !from_github(&url) {
            return Err("The download was sent somewhere other than GitHub.".into());
        }
        let resp = agent.get(&url).call().map_err(|e| format!("Couldn't reach GitHub: {e}."))?;
        match resp.status().as_u16() {
            200 => return Ok(resp),
            301 | 302 | 303 | 307 | 308 => match resp.headers().get("location").and_then(|l| l.to_str().ok()) {
                Some(next) => url = next.to_string(),
                None => return Err("GitHub's answer wasn't what this app expects.".into()),
            },
            404 => return Err("GitHub doesn't have that file.".into()),
            status => return Err(format!("GitHub answered with HTTP {status}.")),
        }
    }
    Err("GitHub redirected too many times.".into())
}

/// A small release file, whole.
fn fetch(agent: &ureq::Agent, url: &str, limit: u64) -> Result<Vec<u8>, String> {
    get(agent, url)?.body_mut().with_config().limit(limit).read_to_vec().map_err(|e| format!("Couldn't download it: {e}."))
}

/// Downloads the installer to `path`, a file that mustn't exist yet, saying
/// how far it's got (in percent) as it goes; then checks it's `want`.
fn save(agent: &ureq::Agent, url: &str, path: &Path, want: &[u8; 32], progress: &mut dyn FnMut(u8)) -> Result<(), String> {
    let failed = |e: std::io::Error| format!("Couldn't download it: {e}.");
    let mut resp = get(agent, url)?;
    let total = resp.body().content_length().filter(|&n| n > 0);
    if total.is_some_and(|n| n > MAX_INSTALLER) {
        return Err("The installer is larger than this app accepts.".into());
    }
    let mut body = resp.body_mut().with_config().limit(MAX_INSTALLER).reader();
    let mut file = File::create_new(path).map_err(|e| format!("Couldn't save it: {e}."))?;
    let mut sha = Context::new(&SHA256);
    let mut buf = vec![0; 64 * 1024];
    let (mut done, mut shown) = (0u64, 0u8);
    loop {
        let n = body.read(&mut buf).map_err(failed)?;
        if n == 0 {
            break;
        }
        file.write_all(&buf[..n]).map_err(|e| format!("Couldn't save it: {e}."))?;
        sha.update(&buf[..n]);
        done += n as u64;
        if let Some(total) = total {
            let percent = (done * 100 / total).min(100) as u8;
            if percent != shown {
                shown = percent;
                progress(percent);
            }
        }
    }
    file.sync_all().map_err(|e| format!("Couldn't save it: {e}."))?;
    if sha.finish().as_ref() != want {
        return Err("The download doesn't match the release's checksum.".into());
    }
    Ok(())
}

/// Downloads release `version`'s installer into `folder` (a new one of its
/// own) and checks it: the release's checksums, signed with a release key,
/// then the installer against them. Its path, once it's safe to run; on any
/// failure the partial download is deleted. `progress` hears how far the
/// installer's download has got, in percent.
pub fn download_installer(version: &str, folder: &Path, mut progress: impl FnMut(u8)) -> Result<PathBuf, String> {
    if parse_version(version).is_none() {
        return Err("That isn't a version of this app.".into());
    }
    let agent = agent();
    let sums = fetch(&agent, &file_url(version, "SHA256SUMS.txt"), MAX_SUMS).map_err(|e| format!("Couldn't get the release's checksums. {e}"))?;
    let sig = fetch(&agent, &file_url(version, "SHA256SUMS.txt.sig"), MAX_SIG).map_err(|e| format!("Couldn't get the release's signature. {e}"))?;
    if !signed(&release_keys(), version, &sums, &sig) {
        return Err(format!("Release {version} isn't signed by Cross Copy Paste."));
    }
    let name = installer_name(version);
    let want = checksum(&sums, &name).ok_or_else(|| format!("Release {version} has no installer."))?;
    let path = folder.join(&name);
    save(&agent, &file_url(version, &name), &path, &want, &mut progress).inspect_err(|_| {
        let _ = fs::remove_file(&path);
    })?;
    Ok(path)
}

#[cfg(test)]
mod tests {
    use super::*;
    use ring::rand::SystemRandom;
    use ring::signature::{Ed25519KeyPair, KeyPair};

    #[test]
    fn versions() {
        assert!(newer("0.5.9", "0.5.8"));
        assert!(newer("0.10.0", "0.9.9"), "numbers, not text");
        assert!(newer("1.0.0", "0.99.99"));
        assert!(!newer("0.5.8", "0.5.8"));
        assert!(!newer("0.5.7", "0.5.8"));
        assert!(newer("0.5.9", "dev"), "a development build is older than any release");
        for bad in ["", "0.5", "0.5.9.1", "0.5.9-rc1", "v0.5.9", "0.5.+9", "0. 5.9", "../0.5.9", "0.5.9/x", "1234567890.0.0"] {
            assert_eq!(parse_version(bad), None, "{bad:?}");
            assert!(!newer(bad, "0.0.1"), "{bad:?}");
        }
        assert_eq!(parse_version("0.5.9"), Some([0, 5, 9]));
        assert_eq!(parse_version(env!("CARGO_PKG_VERSION")).map(|_| ()), Some(()), "this app's own is one");
    }

    /// GET /api/status's "apps": this app's entry, if it's a version at all.
    #[test]
    fn newest_from_the_status() {
        let status = br#"{"mode":"cloud","version":"0.5.9","apps":{"android":"0.5.9","macos":"0.6.0","windows":"0.5.9","cli":"0.5.9"}}"#;
        assert_eq!(newest_in_status(status, "windows").as_deref(), Some("0.5.9"));
        assert_eq!(newest_in_status(status, "macos").as_deref(), Some("0.6.0"));
        assert_eq!(newest_in_status(br#"{"mode":"self-hosted","version":"dev"}"#, "windows"), None, "a build from source says nothing");
        assert_eq!(newest_in_status(br#"{"apps":{"windows":"0.5.9/../../evil"}}"#, "windows"), None);
        assert_eq!(newest_in_status(br#"{"apps":{"windows":7}}"#, "windows"), None);
        assert_eq!(newest_in_status(b"<html>", "windows"), None);
    }

    #[test]
    fn release_files() {
        assert_eq!(
            file_url("0.5.9", &installer_name("0.5.9")),
            "https://github.com/DenocyteLab/CrossCopyPaste/releases/download/v0.5.9/CrossCopyPaste-Setup-v0.5.9.exe"
        );
        assert_eq!(file_url("0.5.9", PORTABLE), "https://github.com/DenocyteLab/CrossCopyPaste/releases/download/v0.5.9/crosscopypaste.exe");
        assert!(from_github("https://github.com/DenocyteLab/CrossCopyPaste/releases/download/v0.5.9/SHA256SUMS.txt"));
        assert!(from_github("https://release-assets.githubusercontent.com/github-production-release-asset/1?sig=x"));
        assert!(from_github("https://objects.githubusercontent.com/x"));
        for elsewhere in [
            "http://github.com/x",
            "https://github.com.example.com/x",
            "https://example.com/github.com",
            "https://github.com@example.com/x",
            "https://githubusercontent.com.example.com/",
            "/relative",
            "",
        ] {
            assert!(!from_github(elsewhere), "{elsewhere:?}");
        }
    }

    /// Both release keys are keys; a signature by either passes, for its
    /// version and its sums only.
    #[test]
    fn signatures() {
        assert_eq!(release_keys().iter().map(Vec::len).collect::<Vec<_>>(), [32, 32]);
        let rng = SystemRandom::new();
        let key = |_| Ed25519KeyPair::from_pkcs8(Ed25519KeyPair::generate_pkcs8(&rng).unwrap().as_ref()).unwrap();
        let (release, spare, other) = (key(0), key(1), key(2));
        let keys = [release.public_key().as_ref().to_vec(), spare.public_key().as_ref().to_vec()];
        let sums = b"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  CrossCopyPaste-Setup-v0.5.9.exe\n";
        let sign = |k: &Ed25519KeyPair, version: &str| {
            let mut message = format!("Cross Copy Paste release v{version}\n").into_bytes();
            message.extend_from_slice(sums);
            crate::b64::encode(k.sign(&message).as_ref())
        };
        assert!(signed(&keys, "0.5.9", sums, sign(&release, "0.5.9").as_bytes()));
        assert!(signed(&keys, "0.5.9", sums, format!("{}\n", sign(&spare, "0.5.9")).as_bytes()), "the spare key, and a newline after it");
        assert!(!signed(&keys, "0.5.9", sums, sign(&other, "0.5.9").as_bytes()), "not a release key");
        assert!(!signed(&keys, "0.6.0", sums, sign(&release, "0.5.9").as_bytes()), "another release's");
        let mut changed = sums.to_vec();
        changed[0] = b'1';
        assert!(!signed(&keys, "0.5.9", &changed, sign(&release, "0.5.9").as_bytes()), "other checksums");
        assert!(!signed(&keys, "0.5.9", sums, b"not base64!"));
        assert!(!signed(&keys, "0.5.9", sums, b""));
        assert!(!signed(&[vec![0; 31]], "0.5.9", sums, sign(&release, "0.5.9").as_bytes()));
    }

    #[test]
    fn checksums() {
        let a = "a".repeat(64);
        let b = "B".repeat(64);
        let sums = format!(
            "{a}  CrossCopyPaste-v0.5.9.apk\n{b} *CrossCopyPaste-Setup-v0.5.9.exe\r\n{}  crosscopypaste.exe\nnot a line\n{a}  two words.txt\n",
            "c".repeat(64)
        );
        assert_eq!(checksum(sums.as_bytes(), "CrossCopyPaste-Setup-v0.5.9.exe"), Some([0xbb; 32]), "binary mode, upper case, CRLF");
        assert_eq!(checksum(sums.as_bytes(), "crosscopypaste.exe"), Some([0xcc; 32]));
        assert_eq!(checksum(sums.as_bytes(), "CrossCopyPaste-Setup-v0.5.8.exe"), None);
        assert_eq!(checksum(sums.as_bytes(), "two words.txt"), None);
        assert_eq!(checksum(format!("{}  x.exe\n", "a".repeat(63)).as_bytes(), "x.exe"), None, "too short");
        assert_eq!(checksum(format!("+{}  x.exe\n", "a".repeat(63)).as_bytes(), "x.exe"), None, "not hex");
        assert_eq!(checksum(b"", "x.exe"), None);
    }

    /// The installed copy runs from the folder the installer wrote down; any
    /// other copy is portable.
    #[test]
    fn installed_or_portable() {
        let folder = r"C:\Users\Ana\AppData\Local\Programs\Cross Copy Paste";
        let exe = format!(r"{folder}\crosscopypaste.exe");
        assert!(is_installed(&exe, Some(folder)));
        assert!(is_installed(&exe, Some(&format!("{folder}\\"))), "a backslash at the end");
        assert!(is_installed(&exe.to_uppercase(), Some(folder)), "in any case");
        assert!(is_installed(&format!(r"\\?\{exe}"), Some(&format!(r"\\?\{folder}"))), "as canonicalize says them");
        assert!(is_installed(&exe, Some(&format!("\"{folder}\""))), "in quotes");
        assert!(!is_installed(r"C:\Users\Ana\Downloads\crosscopypaste.exe", Some(folder)));
        assert!(!is_installed(&format!(r"{folder}\old\crosscopypaste.exe"), Some(folder)), "a folder inside it");
        assert!(!is_installed(&exe, Some(r"C:\Users\Ana\AppData\Local\Programs\Cross Copy")), "a folder that starts the same");
        assert!(!is_installed(&exe, None), "never installed");
        assert!(!is_installed(&exe, Some("")));
        assert!(!is_installed("crosscopypaste.exe", Some(folder)));
    }
}
