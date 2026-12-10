//! Problem reports: when something goes wrong here, the server hears what
//! kind of problem it was (never what was copied), unless the account turned
//! them off on its Account page. At most one of each kind every 10 minutes.
//! An outage (two or more requests in a row that couldn't reach the server)
//! is reported once it can be reached again; a single failed request isn't.

use crate::client::Client;
use std::sync::Mutex;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

static OFF: AtomicBool = AtomicBool::new(false);
/// The spell without the server under way: its first and last failed
/// request, and how many failed.
static SPELL: Mutex<Option<(Instant, Instant, u32)>> = Mutex::new(None);
/// How many requests in a row must have failed to report it: one alone is a
/// blip.
pub const OUTAGE_TRIES: u32 = 2;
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
/// that was an outage (`OUTAGE_TRIES`) just ended: then report "offline".
pub fn reached(ok: bool) -> bool {
    reached_at(ok, Instant::now())
}

fn reached_at(ok: bool, now: Instant) -> bool {
    let mut spell = SPELL.lock().unwrap_or_else(|e| e.into_inner());
    if !ok {
        *spell = Some(match *spell {
            Some((first, _, n)) => (first, now, n + 1),
            None => (now, now, 1),
        });
        return false;
    }
    match spell.take() {
        Some((_, _, n)) => n >= OUTAGE_TRIES,
        None => false,
    }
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

        let t0 = Instant::now();
        let at = |s: u64| t0 + Duration::from_secs(s);
        assert!(!reached_at(true, at(0)), "never away");
        assert!(!reached_at(false, at(0)));
        assert!(!reached_at(false, at(31)));
        assert!(reached_at(true, at(35)), "back after an outage: report it");
        assert!(!reached_at(true, at(36)), "only once");

        assert!(!reached_at(false, at(100)));
        assert!(!reached_at(true, at(400)), "one try, however long");
        assert!(!reached_at(false, at(500)));
        assert!(!reached_at(false, at(502)));
        assert!(reached_at(true, at(503)), "two tries in a row");
    }
}
