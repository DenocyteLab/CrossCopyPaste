//! Problem reports: when something goes wrong here, the server hears what
//! kind of problem it was (never what was copied), unless the account turned
//! them off on its Account page. At most one of each kind every 10 minutes.
//! A spell without the server is reported once it can be reached again.

use crate::client::Client;
use std::sync::Mutex;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

static OFF: AtomicBool = AtomicBool::new(false);
static OFFLINE: AtomicBool = AtomicBool::new(false);
static LAST: Mutex<Vec<(&'static str, Instant)>> = Mutex::new(Vec::new());
const GAP: Duration = Duration::from_secs(10 * 60);

/// The account's choice, from its latest device info.
pub fn allowed(on: bool) {
    OFF.store(!on, Ordering::Relaxed);
}

/// Whether to report a kind of problem now. If so, it counts as reported.
pub fn due(kind: &'static str) -> bool {
    if OFF.load(Ordering::Relaxed) {
        return false;
    }
    let now = Instant::now();
    let mut last = LAST.lock().unwrap_or_else(|e| e.into_inner());
    match last.iter_mut().find(|(k, _)| *k == kind) {
        Some((_, at)) if now.duration_since(*at) < GAP => false,
        Some((_, at)) => {
            *at = now;
            true
        }
        None => {
            last.push((kind, now));
            true
        }
    }
}

/// A request reached the server, or couldn't. True when a spell without it
/// just ended: then report "offline".
pub fn reached(ok: bool) -> bool {
    let was_offline = OFFLINE.swap(!ok, Ordering::Relaxed);
    ok && was_offline
}

/// Reports a kind of problem with `client`, if one is due. Never fails.
pub fn send(client: &Client, kind: &'static str) {
    if due(kind) {
        let _ = client.report(kind, "Windows");
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // One test: the state is shared, and tests run at the same time.
    #[test]
    fn reports_are_rationed_and_can_be_turned_off() {
        assert!(due("decrypt-failed"));
        assert!(!due("decrypt-failed"), "again within 10 minutes");
        assert!(due("clipboard-failed"), "another kind");

        allowed(false);
        assert!(!due("offline"));
        allowed(true);

        assert!(!reached(true), "never away");
        assert!(!reached(false));
        assert!(!reached(false));
        assert!(reached(true), "back: report it");
        assert!(!reached(true), "only once");
    }
}
