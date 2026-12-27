//! Keeps the watch stream to the daemon open and relays it to the UI
//! (spec §4.1, §5.1).

use std::path::{Path, PathBuf};
use std::sync::Mutex;
use std::time::Duration;

use bytes::Bytes;
use http_body_util::{BodyExt, Full, Limited};
use hyper::{header, Request};
use serde::Serialize;

use crate::forward::{internal, open, parse_response, unreachable, ApiErr};
use crate::platform::UnsafeSocket;
use crate::sse::SseParser;

pub const BACKOFF: &[Duration] = &[
    Duration::from_millis(500),
    Duration::from_secs(1),
    Duration::from_secs(2),
    Duration::from_secs(4),
    Duration::from_secs(8),
    Duration::from_secs(10),
];
/// Without any byte (events or the 15 s ping) for this long, the stream is dead.
pub const DEAD_AFTER: Duration = Duration::from_secs(45);
/// Error answers (409, 404, 503) are small.
const MAX_ERROR_BODY: usize = 64 << 10;

#[derive(Debug, Clone, PartialEq, Serialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum WatchMsg {
    Connecting,
    Event {
        event: serde_json::Value,
    },
    /// code: what the UI shows (translated); reason: the technical detail,
    /// for logs and to tell a starting daemon (503) apart.
    Down {
        code: DownReason,
        reason: String,
    },
}

/// Why the watch stream is down. The UI translates these codes; no English
/// text from the shell reaches the banner (G5).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum DownReason {
    /// The daemon did not answer the subscription in time.
    NoAnswer,
    /// The socket is missing or refuses connections.
    Unreachable,
    /// The daemon refused: too many watchers.
    Busy,
    /// The daemon answered with another error.
    Error,
    /// No bytes (not even the heartbeat) for too long.
    Silent,
    /// The daemon ended the stream.
    Closed,
    /// The stream broke or could not be parsed.
    Broken,
}

pub fn backoff(schedule: &[Duration], attempt: usize) -> Duration {
    schedule[attempt.min(schedule.len() - 1)]
}

enum End {
    /// The connection failed or ended; the code is shown to the user, the
    /// detail is logged.
    Closed(DownReason, String),
    /// The UI no longer listens.
    ReceiverGone,
}

/// One connection: delivers events until it ends.
async fn stream_once<F: FnMut(WatchMsg) -> bool>(
    socket: &Path,
    deliver: &mut F,
    dead_after: Duration,
) -> End {
    let opened = tokio::time::timeout(dead_after, async {
        let mut tx = open(socket).await?;
        let req = Request::get("/v1/watch")
            .header(header::HOST, "blackup")
            .header(header::ACCEPT, "text/event-stream")
            .body(Full::new(Bytes::new()))
            .map_err(internal)?;
        tx.send_request(req).await.map_err(unreachable)
    })
    .await;
    let resp = match opened {
        Err(_) => {
            return End::Closed(
                DownReason::NoAnswer,
                "the blackup daemon did not answer".into(),
            )
        }
        Ok(Err(e)) if e.kind == "unreachable" => {
            return End::Closed(DownReason::Unreachable, e.message)
        }
        Ok(Err(e)) => return End::Closed(DownReason::Error, e.message),
        Ok(Ok(r)) => r,
    };
    let status = resp.status().as_u16();
    if status != 200 {
        let body = match Limited::new(resp.into_body(), MAX_ERROR_BODY)
            .collect()
            .await
        {
            Ok(c) => c.to_bytes(),
            Err(e) => {
                eprintln!("blackup-gui: cannot read the watch error answer: {e}");
                Bytes::new()
            }
        };
        let e: ApiErr = match parse_response(status, Vec::new(), &body) {
            Err(e) => e,
            Ok(_) => internal(format!("unexpected answer {status}")),
        };
        let code = if e.kind == "conflict" {
            DownReason::Busy
        } else {
            DownReason::Error
        };
        return End::Closed(code, e.message);
    }
    let mut body = resp.into_body();
    let mut parser = SseParser::new();
    loop {
        let frame = match tokio::time::timeout(dead_after, body.frame()).await {
            Err(_) => {
                return End::Closed(
                    DownReason::Silent,
                    format!(
                        "no sign of life from the blackup daemon for {} s",
                        dead_after.as_secs_f32()
                    ),
                )
            }
            Ok(None) => {
                return End::Closed(
                    DownReason::Closed,
                    "the blackup daemon closed the watch stream".into(),
                )
            }
            Ok(Some(Err(e))) => {
                return End::Closed(DownReason::Broken, format!("the watch stream broke: {e}"))
            }
            Ok(Some(Ok(f))) => f,
        };
        let Ok(data) = frame.into_data() else {
            continue;
        };
        let events = match parser.feed(&data) {
            Ok(evs) => evs,
            Err(e) => return End::Closed(DownReason::Broken, e.to_string()),
        };
        for ev in events {
            if ev.event != "change" {
                continue;
            }
            let event = match serde_json::from_str::<serde_json::Value>(&ev.data) {
                Ok(v) => v,
                Err(e) => {
                    eprintln!("blackup-gui: skipping a malformed watch event: {e}");
                    continue;
                }
            };
            if !deliver(WatchMsg::Event { event }) {
                return End::ReceiverGone;
            }
        }
    }
}

/// Runs until `sink` returns false (the UI is gone) or the task is aborted.
/// Order: connecting once; events; down once per transition into "down";
/// retries while down are silent. `resolve` picks the socket for every
/// connect attempt (v0.5.1 spec §3.2), so a daemon restarted at the other
/// candidate location is found again.
pub async fn run<R, F>(resolve: R, mut sink: F, schedule: &[Duration], dead_after: Duration)
where
    R: Fn() -> Result<PathBuf, UnsafeSocket>,
    F: FnMut(WatchMsg) -> bool,
{
    if !sink(WatchMsg::Connecting) {
        return;
    }
    let mut down = false;
    let mut attempt = 0usize;
    loop {
        let mut got_event = false;
        let end = {
            let mut deliver = |m: WatchMsg| {
                got_event = true;
                down = false;
                sink(m)
            };
            match resolve() {
                Ok(socket) => stream_once(&socket, &mut deliver, dead_after).await,
                // an unsafe primary socket counts as "daemon not running"
                // and is never connected to (spec §3.2)
                Err(e) => End::Closed(DownReason::Unreachable, unreachable(e).message),
            }
        };
        let (code, reason) = match end {
            End::ReceiverGone => return,
            End::Closed(c, r) => (c, r),
        };
        if got_event {
            attempt = 0;
        }
        if !down {
            down = true;
            // the banner shows only the translated code; keep the detail in the log
            eprintln!("blackup-gui: the daemon's watch stream is down: {reason}");
            if !sink(WatchMsg::Down { code, reason }) {
                return;
            }
        }
        tokio::time::sleep(backoff(schedule, attempt)).await;
        attempt += 1;
    }
}

/// The one running watch loop (spec §5.1: a new subscription replaces it).
#[derive(Default)]
pub struct WatchTask(Mutex<Option<tauri::async_runtime::JoinHandle<()>>>);

impl WatchTask {
    pub fn replace(&self, h: tauri::async_runtime::JoinHandle<()>) {
        if let Some(old) = self.0.lock().unwrap().replace(h) {
            old.abort();
        }
    }

    pub fn stop(&self) {
        if let Some(h) = self.0.lock().unwrap().take() {
            h.abort();
        }
    }
}

/// Starts (or restarts) relaying the daemon's watch stream to the UI.
#[tauri::command]
pub fn watch_subscribe(
    state: tauri::State<'_, WatchTask>,
    on_event: tauri::ipc::Channel<WatchMsg>,
) -> Result<(), ApiErr> {
    let handle = tauri::async_runtime::spawn(async move {
        run(
            crate::platform::resolve_socket,
            move |m| on_event.send(m).is_ok(),
            BACKOFF,
            DEAD_AFTER,
        )
        .await;
    });
    state.replace(handle);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::test_support::{queue, FakeDaemon, Reply};
    use std::path::Path;
    use std::sync::{Arc, Mutex};
    use tokio::sync::mpsc;

    const FAST: &[Duration] = &[
        Duration::from_millis(20),
        Duration::from_millis(40),
        Duration::from_millis(80),
    ];

    type Log = Arc<Mutex<Vec<WatchMsg>>>;

    fn event_chunk(boot: &str, rev: u64) -> Vec<u8> {
        format!(
            "event: change\ndata: {{\"boot\":\"{boot}\",\"rev\":{rev},\"topics\":[\"status\"],\"summary\":{{\"overall\":\"ok\"}}}}\n\n"
        )
        .into_bytes()
    }

    fn label(m: &WatchMsg) -> String {
        match m {
            WatchMsg::Connecting => "connecting".into(),
            WatchMsg::Down { .. } => "down".into(),
            WatchMsg::Event { event } => format!("event:{}", event["boot"].as_str().unwrap_or("?")),
        }
    }

    /// The code of the first down message (G5: the UI translates it).
    fn down_code(log: &Log) -> DownReason {
        log.lock()
            .unwrap()
            .iter()
            .find_map(|m| match m {
                WatchMsg::Down { code, .. } => Some(*code),
                _ => None,
            })
            .expect("no down message")
    }

    fn labels(log: &Log) -> Vec<String> {
        log.lock().unwrap().iter().map(label).collect()
    }

    fn spawn_run(sock: &Path, log: &Log, dead_after: Duration) -> tokio::task::JoinHandle<()> {
        spawn_run_with(sock, log, FAST, dead_after)
    }

    fn spawn_run_with(
        sock: &Path,
        log: &Log,
        schedule: &'static [Duration],
        dead_after: Duration,
    ) -> tokio::task::JoinHandle<()> {
        let sock = sock.to_path_buf();
        spawn_resolving(move || Ok(sock.clone()), log, schedule, dead_after)
    }

    fn spawn_resolving(
        resolve: impl Fn() -> Result<PathBuf, UnsafeSocket> + Send + 'static,
        log: &Log,
        schedule: &'static [Duration],
        dead_after: Duration,
    ) -> tokio::task::JoinHandle<()> {
        let log = log.clone();
        tokio::spawn(async move {
            run(
                resolve,
                move |m| {
                    log.lock().unwrap().push(m);
                    true
                },
                schedule,
                dead_after,
            )
            .await
        })
    }

    async fn wait_for(log: &Log, what: impl Fn(&[String]) -> bool) {
        for _ in 0..300 {
            if what(&labels(log)) {
                return;
            }
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
        panic!("timed out; got {:?}", labels(log));
    }

    #[test]
    fn backoff_schedule_caps_at_ten_seconds() {
        let got: Vec<u64> = (0..8)
            .map(|a| backoff(BACKOFF, a).as_millis() as u64)
            .collect();
        assert_eq!(got, vec![500, 1000, 2000, 4000, 8000, 10000, 10000, 10000]);
        assert_eq!(DEAD_AFTER, Duration::from_secs(45));
    }

    #[test]
    fn messages_serialize_with_a_type_tag() {
        assert_eq!(
            serde_json::to_string(&WatchMsg::Connecting).unwrap(),
            r#"{"type":"connecting"}"#
        );
        assert_eq!(
            serde_json::to_string(&WatchMsg::Down {
                code: DownReason::NoAnswer,
                reason: "x".into()
            })
            .unwrap(),
            r#"{"type":"down","code":"no_answer","reason":"x"}"#
        );
        let ev = WatchMsg::Event {
            event: serde_json::json!({"rev": 1}),
        };
        assert_eq!(
            serde_json::to_string(&ev).unwrap(),
            r#"{"type":"event","event":{"rev":1}}"#
        );
    }

    /// Every variant once. The match below fails to compile when a variant is
    /// added, as a reminder to add it here and to DOWN_REASONS in ipc.ts.
    const ALL_DOWN_REASONS: [DownReason; 7] = [
        DownReason::NoAnswer,
        DownReason::Unreachable,
        DownReason::Busy,
        DownReason::Error,
        DownReason::Silent,
        DownReason::Closed,
        DownReason::Broken,
    ];

    #[test]
    fn down_reasons_match_the_ui_list() {
        for r in ALL_DOWN_REASONS {
            match r {
                DownReason::NoAnswer
                | DownReason::Unreachable
                | DownReason::Busy
                | DownReason::Error
                | DownReason::Silent
                | DownReason::Closed
                | DownReason::Broken => {}
            }
        }
        let rust: Vec<String> = ALL_DOWN_REASONS
            .iter()
            .map(|r| {
                serde_json::to_value(r)
                    .unwrap()
                    .as_str()
                    .unwrap()
                    .to_string()
            })
            .collect();
        // the UI list (its DaemonBanner test checks a text exists for each one)
        let ipc = include_str!("../../src/lib/ipc.ts");
        let start = ipc
            .find("DOWN_REASONS = [")
            .expect("DOWN_REASONS in ipc.ts");
        let list = &ipc[start..];
        let list = &list[list.find('[').unwrap() + 1..list.find(']').unwrap()];
        let ui: Vec<String> = list
            .split(',')
            .map(|s| s.trim().trim_matches('\'').to_string())
            .filter(|s| !s.is_empty())
            .collect();
        assert_eq!(rust, ui);
    }

    #[tokio::test]
    async fn reconnects_after_daemon_restart_with_new_boot() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (tx1, rx1) = mpsc::unbounded_channel();
        let d1 = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx1,
            }]),
        );
        tx1.send(event_chunk("A", 1)).unwrap();
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.contains(&"event:A".to_string())).await;

        d1.stop(); // the daemon goes away …
        drop(tx1); // … and its stream ends
        wait_for(&log, |l| l.last().map(String::as_str) == Some("down")).await;
        tokio::time::sleep(Duration::from_millis(200)).await; // several silent retries

        let (tx2, rx2) = mpsc::unbounded_channel();
        let _d2 = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx2,
            }]),
        );
        tx2.send(event_chunk("B", 1)).unwrap();
        wait_for(&log, |l| l.contains(&"event:B".to_string())).await;

        assert_eq!(
            labels(&log),
            vec!["connecting", "event:A", "down", "event:B"]
        );
        task.abort();
    }

    /// Review focus 1 (spec §3.2): the daemon restarts at the other
    /// candidate; the loop resolves the socket per connect and resumes there.
    #[tokio::test]
    async fn watch_reconnects_to_other_candidate() {
        let dir = tempfile::tempdir().unwrap();
        let (a, b) = (dir.path().join("a.sock"), dir.path().join("b.sock"));
        let (tx1, rx1) = mpsc::unbounded_channel();
        let d1 = FakeDaemon::start(
            &a,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx1,
            }]),
        );
        tx1.send(event_chunk("A", 1)).unwrap();
        let log: Log = Arc::default();
        // SAFETY: getuid has no preconditions and cannot fail.
        let uid = unsafe { libc::getuid() };
        let cands = vec![a.clone(), b.clone()];
        let task = spawn_resolving(
            move || crate::platform::pick_socket(&cands, uid),
            &log,
            FAST,
            Duration::from_secs(5),
        );
        wait_for(&log, |l| l.contains(&"event:A".to_string())).await;

        d1.stop();
        drop(tx1);
        wait_for(&log, |l| l.last().map(String::as_str) == Some("down")).await;

        let (tx2, rx2) = mpsc::unbounded_channel();
        let _d2 = FakeDaemon::start(
            &b,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx2,
            }]),
        );
        tx2.send(event_chunk("B", 1)).unwrap();
        wait_for(&log, |l| l.contains(&"event:B".to_string())).await;
        assert_eq!(
            labels(&log),
            vec!["connecting", "event:A", "down", "event:B"]
        );
        task.abort();
    }

    /// S1: candidate 1 is a live socket of another user and nothing else
    /// answers: the watch loop reports the daemon down and never dials it.
    #[tokio::test]
    async fn watch_never_dials_foreign_first_socket() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (_tx, rx) = mpsc::unbounded_channel();
        let d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        let log: Log = Arc::default();
        // SAFETY: getuid has no preconditions and cannot fail.
        let uid = unsafe { libc::getuid() };
        // the socket is ours, so pick for another uid: it looks foreign
        let cands = vec![sock.clone()];
        let task = spawn_resolving(
            move || crate::platform::pick_socket(&cands, uid + 1),
            &log,
            FAST,
            Duration::from_secs(5),
        );
        wait_for(&log, |l| l.last().map(String::as_str) == Some("down")).await;
        tokio::time::sleep(Duration::from_millis(200)).await; // several retries
        task.abort();
        assert_eq!(down_code(&log), DownReason::Unreachable);
        assert_eq!(labels(&log), vec!["connecting", "down"]);
        assert!(
            d.requests.lock().unwrap().is_empty(),
            "dialed a foreign socket"
        );
    }

    /// Review P4-86b: a daemon that accepts, sends one event and drops the
    /// stream again and again never climbs the backoff ladder, because any
    /// event resets it. The second step is far beyond the test's wait.
    #[tokio::test]
    async fn a_flapping_daemon_is_retried_at_the_first_step() {
        const LADDER: &[Duration] = &[Duration::from_millis(20), Duration::from_secs(60)];
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let flaps = 5;
        let replies = (0..flaps)
            .map(|i| {
                let (tx, rx) = mpsc::unbounded_channel();
                tx.send(event_chunk(&format!("F{i}"), 1)).unwrap();
                // tx dropped here: the stream ends right after its event
                Reply::Stream {
                    status: 200,
                    chunks: rx,
                }
            })
            .collect();
        let _d = FakeDaemon::start(&sock, queue(replies));
        let log: Log = Arc::default();
        let task = spawn_run_with(&sock, &log, LADDER, Duration::from_secs(5));
        let last = format!("event:F{}", flaps - 1);
        wait_for(&log, |l| l.contains(&last)).await;
        let mut want = vec!["connecting".to_string()];
        for i in 0..flaps {
            want.push(format!("event:F{i}"));
            if i + 1 < flaps {
                want.push("down".into());
            }
        }
        let got = labels(&log);
        assert_eq!(got[..want.len()], want[..]);
        task.abort();
    }

    #[tokio::test]
    async fn down_is_reported_once_while_the_socket_is_missing() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.len() >= 2).await;
        tokio::time::sleep(Duration::from_millis(300)).await;
        assert_eq!(labels(&log), vec!["connecting", "down"]);
        assert_eq!(down_code(&log), DownReason::Unreachable);
        let (tx, rx) = mpsc::unbounded_channel();
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        tx.send(event_chunk("C", 3)).unwrap();
        wait_for(&log, |l| l.contains(&"event:C".to_string())).await;
        task.abort();
    }

    #[tokio::test]
    async fn a_silent_stream_counts_as_dead() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (_tx, rx) = mpsc::unbounded_channel::<Vec<u8>>(); // kept open, never sends
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_millis(300));
        wait_for(&log, |l| l.last().map(String::as_str) == Some("down")).await;
        let reason = match log.lock().unwrap().last().unwrap() {
            WatchMsg::Down { reason, .. } => reason.clone(),
            _ => unreachable!(),
        };
        assert!(reason.contains("no sign of life"), "{reason}");
        assert_eq!(down_code(&log), DownReason::Silent);
        task.abort();
    }

    #[tokio::test]
    async fn heartbeats_keep_the_stream_alive() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (tx, rx) = mpsc::unbounded_channel();
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        tx.send(event_chunk("D", 1)).unwrap();
        let log: Log = Arc::default();
        // pings every 100 ms against a 1 s limit: a stall of the test
        // runner up to 900 ms does not count as a dead stream (P4-86c)
        let task = spawn_run(&sock, &log, Duration::from_secs(1));
        for _ in 0..20 {
            tokio::time::sleep(Duration::from_millis(100)).await;
            tx.send(b": ping\n\n".to_vec()).unwrap();
        }
        assert_eq!(labels(&log), vec!["connecting", "event:D"]);
        task.abort();
    }

    #[tokio::test]
    async fn a_refused_subscription_is_down_with_the_daemons_message() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::json(
                409,
                r#"{"kind":"conflict","error":"too many watchers"}"#,
            )]),
        );
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.len() >= 2).await;
        match &log.lock().unwrap()[1] {
            WatchMsg::Down { reason, .. } => {
                assert!(reason.contains("too many watchers"), "{reason}")
            }
            m => panic!("unexpected {m:?}"),
        }
        assert_eq!(down_code(&log), DownReason::Busy);
        task.abort();
    }

    #[tokio::test]
    async fn another_error_answer_is_down_with_the_error_code() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::json(
                500,
                r#"{"kind":"internal","error":"boom"}"#,
            )]),
        );
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.len() >= 2).await;
        assert_eq!(down_code(&log), DownReason::Error);
        task.abort();
    }

    #[tokio::test]
    async fn a_stream_the_daemon_ends_is_down_with_the_closed_code() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (tx, rx) = mpsc::unbounded_channel();
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        tx.send(event_chunk("F", 1)).unwrap();
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.contains(&"event:F".to_string())).await;
        drop(tx); // the daemon ends the stream cleanly
        wait_for(&log, |l| l.last().map(String::as_str) == Some("down")).await;
        assert_eq!(down_code(&log), DownReason::Closed);
        task.abort();
    }

    #[tokio::test]
    async fn a_broken_stream_is_down_with_the_broken_code() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (tx, rx) = mpsc::unbounded_channel();
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        tx.send(vec![b'x'; 2 << 20]).unwrap(); // one line beyond the SSE parser's limit
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.last().map(String::as_str) == Some("down")).await;
        assert_eq!(down_code(&log), DownReason::Broken);
        task.abort();
    }

    #[tokio::test]
    async fn an_oversized_error_answer_is_read_only_up_to_64_kib() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let pad = "x".repeat(200 << 10);
        let body = format!(r#"{{"kind":"conflict","error":"{pad}"}}"#);
        let _d = FakeDaemon::start(&sock, queue(vec![Reply::json(409, &body)]));
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.len() >= 2).await;
        match &log.lock().unwrap()[1] {
            WatchMsg::Down { reason, .. } => {
                assert!(reason.len() < 1024, "reason carries {} bytes", reason.len());
                assert!(reason.contains("409"), "{reason}");
            }
            m => panic!("unexpected {m:?}"),
        }
        task.abort();
    }

    #[tokio::test]
    async fn malformed_event_data_is_skipped() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let (tx, rx) = mpsc::unbounded_channel();
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Stream {
                status: 200,
                chunks: rx,
            }]),
        );
        tx.send(b"event: change\ndata: {broken\n\n".to_vec())
            .unwrap();
        tx.send(event_chunk("E", 2)).unwrap();
        let log: Log = Arc::default();
        let task = spawn_run(&sock, &log, Duration::from_secs(5));
        wait_for(&log, |l| l.contains(&"event:E".to_string())).await;
        assert_eq!(labels(&log), vec!["connecting", "event:E"]);
        task.abort();
    }

    #[tokio::test]
    async fn the_loop_ends_when_the_receiver_is_gone() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let handle = tokio::spawn(run(
            move || Ok(sock.clone()),
            |_| false,
            FAST,
            Duration::from_secs(5),
        ));
        tokio::time::timeout(Duration::from_secs(2), handle)
            .await
            .expect("loop must end")
            .unwrap();
    }

    #[tokio::test]
    async fn replace_aborts_the_previous_subscriber() {
        let state = WatchTask::default();
        let (tx, rx) = tokio::sync::oneshot::channel::<()>();
        state.replace(tauri::async_runtime::spawn(async move {
            let _keep = tx; // dropped when the task is aborted
            std::future::pending::<()>().await;
        }));
        state.replace(tauri::async_runtime::spawn(async {}));
        assert!(tokio::time::timeout(Duration::from_secs(2), rx)
            .await
            .unwrap()
            .is_err());
        state.stop();
    }
}
