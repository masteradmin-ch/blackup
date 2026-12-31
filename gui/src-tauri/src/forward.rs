//! The `api` command: checks a request against the allow-list and forwards
//! it 1:1 to the daemon's Unix socket (spec §5.1). No business logic here.

use std::fmt;
use std::path::{Path, PathBuf};
use std::time::Duration;

use bytes::Bytes;
use http_body_util::{BodyExt, Full, LengthLimitError, Limited};
use hyper::client::conn::http1::SendRequest;
use hyper::{header, Method, Request, StatusCode};
use hyper_util::rt::TokioIo;
use serde::{Deserialize, Serialize};
use tokio::net::UnixStream;

pub const MAX_PATH: usize = 2048;
pub const MAX_BODY: usize = 1 << 20;
/// Largest answer the GUI accepts (a long history or event list stays far
/// below; this only guards the webview against a runaway response).
pub const MAX_RESPONSE: usize = 64 << 20;
pub const TIMEOUT: Duration = Duration::from_secs(30);
pub const LONG_TIMEOUT: Duration = Duration::from_secs(30 * 60);
const NOTE_HEADER: &str = "blackup-note";
/// The code of the error for an answer over the limit, as in lib/ipc.ts.
const ANSWER_TOO_LARGE: &str = "answer_too_large";
/// Requests that may run for minutes (backup run, hub listings).
const LONG_ROUTES: &[(&str, &str)] = &[
    ("POST", "/v1/restore/preview"),
    ("POST", "/v1/backup/run"),
    // the first list from the hub can take 2 minutes
    ("POST", "/v1/explorer/states"),
    ("GET", "/v1/backup/hub-settings"),
    ("POST", "/v1/backup/hub-settings"),
    // a test mail may use the daemon's whole 2-minute mail timeout
    ("POST", "/v1/notify/test"),
];
/// Per-pool routes with the long limit: a bulk conflict resolve renames and
/// records many files (`/v1/pools/{ref}/conflicts/resolve`).
fn is_long_pool_route(method: &str, route: &str) -> bool {
    method == "POST"
        && route
            .strip_prefix("/v1/pools/")
            .and_then(|r| r.strip_suffix("/conflicts/resolve"))
            .is_some_and(|ref_| !ref_.is_empty() && !ref_.contains('/'))
}

/// Daemon routes the GUI never uses (spec §7: `backup init` with its
/// passphrase and paper key stays on the command line; the watch stream
/// has its own command). The daemon keeps `/v1/restore` and `/v1/versions`
/// for the command line and older windows; this one starts jobs
/// (`/v1/restore/start`) and asks the explorer.
const DENIED_ROUTES: &[&str] = &[
    "/v1/backup/init",
    "/v1/watch",
    "/v1/restore",
    "/v1/versions",
];

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct ApiOk {
    pub status: u16,
    pub body: serde_json::Value,
    pub notes: Vec<String>,
}

/// kind: the daemon's kinds ("usage", "not_found", "conflict", "internal"),
/// or "unreachable", "refused", "timeout" from the shell itself.
#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct ApiErr {
    pub kind: String,
    pub message: String,
    pub code: Option<String>,
}

impl ApiErr {
    pub fn new(kind: &str, message: impl Into<String>) -> ApiErr {
        ApiErr {
            kind: kind.to_string(),
            message: message.into(),
            code: None,
        }
    }

    /// With a code by which the window finds its own words.
    pub fn with_code(self, code: &str) -> ApiErr {
        ApiErr {
            code: Some(code.to_string()),
            ..self
        }
    }
}

impl fmt::Display for ApiErr {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.kind, self.message)
    }
}

pub fn internal(e: impl fmt::Display) -> ApiErr {
    ApiErr::new("internal", e.to_string())
}

fn refused(msg: impl Into<String>) -> ApiErr {
    ApiErr::new("refused", msg)
}

pub fn unreachable(e: impl fmt::Display) -> ApiErr {
    ApiErr::new(
        "unreachable",
        format!("blackup daemon is not reachable: {e}"),
    )
}

fn hex(b: u8) -> Option<u8> {
    match b {
        b'0'..=b'9' => Some(b - b'0'),
        b'a'..=b'f' => Some(b - b'a' + 10),
        b'A'..=b'F' => Some(b - b'A' + 10),
        _ => None,
    }
}

/// %XX-decodes s (plus_is_space: '+' means ' ', as in a query); None on a
/// broken escape or when the result is not UTF-8.
fn unescape(s: &str, plus_is_space: bool) -> Option<String> {
    let b = s.as_bytes();
    let mut out = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        match b[i] {
            b'%' => {
                let hi = hex(*b.get(i + 1)?)?;
                let lo = hex(*b.get(i + 2)?)?;
                out.push(hi << 4 | lo);
                i += 3;
            }
            b'+' if plus_is_space => {
                out.push(b' ');
                i += 1;
            }
            c => {
                out.push(c);
                i += 1;
            }
        }
    }
    String::from_utf8(out).ok()
}

/// One Blackup-Note header value, as url.QueryUnescape reads it. Unlike Go
/// this also rejects values that decode to non-UTF-8 (they cannot be shown).
pub fn decode_note(v: &str) -> Option<String> {
    unescape(v, true)
}

/// The route of a path as the daemon routes it: without the query,
/// %XX-decoded. None on a broken escape.
fn decoded_route(path: &str) -> Option<String> {
    unescape(path.split('?').next().unwrap_or(""), false)
}

/// The allow-list (spec §5.1). Returns the method to use.
pub fn check_request(method: &str, path: &str, body_len: usize) -> Result<Method, ApiErr> {
    let m = match method {
        "GET" => Method::GET,
        "POST" => Method::POST,
        "PUT" => Method::PUT,
        "DELETE" => Method::DELETE,
        _ => return Err(refused(format!("method {method:?} is not allowed"))),
    };
    if path.len() > MAX_PATH {
        return Err(refused("the path is too long"));
    }
    if body_len > MAX_BODY {
        return Err(refused("the request body is too large"));
    }
    if path
        .chars()
        .any(|c| c.is_control() || c.is_whitespace() || c == '#')
    {
        return Err(refused("the path contains a character that is not allowed"));
    }
    let decoded = decoded_route(path).ok_or_else(|| refused("the path has a broken escape"))?;
    if !decoded.starts_with("/v1/") {
        return Err(refused("only /v1/ paths are allowed"));
    }
    if decoded.contains("//") || decoded.split('/').any(|seg| seg == "." || seg == "..") {
        return Err(refused("the path must not contain empty, . or .. segments"));
    }
    let norm = decoded.trim_end_matches('/');
    if norm == "/v1/remote/serve"
        || norm.starts_with("/v1/remote/serve/")
        || DENIED_ROUTES.contains(&norm)
    {
        return Err(refused("this path is not available to the GUI"));
    }
    Ok(m)
}

/// The time limit for a request. Matched on the route as the allow-list
/// sees it (decoded, without query and trailing `/`), so `/v1/backup/run/` or
/// `/v1/backup/%72un` gets the long limit, too (P4-85b1).
pub fn timeout_for(method: &str, path: &str) -> Duration {
    let route = decoded_route(path).unwrap_or_default();
    let route = route.trim_end_matches('/');
    if LONG_ROUTES.iter().any(|(m, r)| *m == method && *r == route)
        || is_long_pool_route(method, route)
    {
        LONG_TIMEOUT
    } else {
        TIMEOUT
    }
}

#[derive(Deserialize)]
struct WireError {
    #[serde(default)]
    kind: String,
    #[serde(default, rename = "error")]
    message: String,
    #[serde(default)]
    code: Option<String>,
}

/// The answer as the Go client reads it (internal/api/client.go: call,
/// errorOf): below 300 a JSON body (empty: null); otherwise the typed
/// error, or kind internal with the status line when the body is not one.
pub fn parse_response(status: u16, notes: Vec<String>, body: &[u8]) -> Result<ApiOk, ApiErr> {
    if status < 300 {
        let body = if body.iter().all(u8::is_ascii_whitespace) {
            serde_json::Value::Null
        } else {
            serde_json::from_slice(body)
                .map_err(|e| internal(format!("the daemon answered nonsense: {e}")))?
        };
        return Ok(ApiOk {
            status,
            body,
            notes,
        });
    }
    match serde_json::from_slice::<WireError>(body) {
        Ok(e) if !e.kind.is_empty() => Err(ApiErr {
            kind: e.kind,
            message: e.message,
            code: e.code.filter(|c| !c.is_empty()),
        }),
        _ => {
            let reason = StatusCode::from_u16(status)
                .ok()
                .and_then(|s| s.canonical_reason())
                .unwrap_or("");
            Err(internal(
                format!("{status} {reason}").trim_end().to_string(),
            ))
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct Limits {
    pub timeout: Duration,
    pub max_response: usize,
}

/// Forwards one request with the limits of spec §5.1.
pub async fn call(
    socket: &Path,
    method: &str,
    path: &str,
    body: Option<&serde_json::Value>,
) -> Result<ApiOk, ApiErr> {
    let limits = Limits {
        timeout: timeout_for(method, path),
        max_response: MAX_RESPONSE,
    };
    call_with(socket, method, path, body, limits).await
}

pub async fn call_with(
    socket: &Path,
    method: &str,
    path: &str,
    body: Option<&serde_json::Value>,
    limits: Limits,
) -> Result<ApiOk, ApiErr> {
    let bytes = match body {
        Some(v) => serde_json::to_vec(v).map_err(internal)?,
        None => Vec::new(),
    };
    let m = check_request(method, path, bytes.len())?;
    match tokio::time::timeout(
        limits.timeout,
        send(socket, m, path, bytes, limits.max_response),
    )
    .await
    {
        Ok(r) => r,
        Err(_) => Err(ApiErr::new(
            "timeout",
            format!(
                "the blackup daemon did not answer within {} s",
                limits.timeout.as_secs_f32()
            ),
        )),
    }
}

/// Connects to the daemon's socket and starts the HTTP/1.1 client
/// connection (shared with the watch stream).
pub async fn open(socket: &Path) -> Result<SendRequest<Full<Bytes>>, ApiErr> {
    let stream = UnixStream::connect(socket).await.map_err(unreachable)?;
    let (tx, conn) = hyper::client::conn::http1::handshake(TokioIo::new(stream))
        .await
        .map_err(unreachable)?;
    tokio::spawn(async move {
        let _ = conn.await;
    });
    Ok(tx)
}

async fn send(
    socket: &Path,
    m: Method,
    path: &str,
    bytes: Vec<u8>,
    max_response: usize,
) -> Result<ApiOk, ApiErr> {
    let mut tx = open(socket).await?;
    let req = Request::builder()
        .method(m)
        .uri(path)
        .header(header::HOST, "blackup")
        .header(header::CONTENT_TYPE, "application/json")
        .body(Full::new(Bytes::from(bytes)))
        .map_err(|e| refused(format!("invalid path: {e}")))?;
    let resp = tx.send_request(req).await.map_err(unreachable)?;
    let status = resp.status().as_u16();
    let notes = resp
        .headers()
        .get_all(NOTE_HEADER)
        .iter()
        .filter_map(|v| v.to_str().ok())
        .filter_map(decode_note)
        .collect();
    let body = Limited::new(resp.into_body(), max_response)
        .collect()
        .await
        .map_err(|e| {
            if e.is::<LengthLimitError>() {
                ApiErr {
                    code: Some(ANSWER_TOO_LARGE.to_string()),
                    ..internal(format!("cannot read the daemon's answer: {e}"))
                }
            } else {
                // the daemon died or dropped the connection mid-answer
                unreachable(format!("its answer broke off: {e}"))
            }
        })?
        .to_bytes();
    parse_response(status, notes, &body)
}

/// Forwards one request from the UI to the daemon (spec §5.1).
#[tauri::command]
pub async fn api(
    method: String,
    path: String,
    body: Option<serde_json::Value>,
) -> Result<ApiOk, ApiErr> {
    // decided per request (spec §3.2): a daemon restarted elsewhere is found again
    call_resolved(
        crate::platform::resolve_socket(),
        &method,
        &path,
        body.as_ref(),
    )
    .await
}

/// call on the picked socket; an unsafe primary socket (not an own socket)
/// is reported like a daemon that is not running and never connected to.
async fn call_resolved(
    socket: Result<PathBuf, crate::platform::UnsafeSocket>,
    method: &str,
    path: &str,
    body: Option<&serde_json::Value>,
) -> Result<ApiOk, ApiErr> {
    call(&socket.map_err(unreachable)?, method, path, body).await
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::test_support::{queue, FakeDaemon, Reply};
    use serde_json::json;
    use std::time::Duration;

    // --- allow-list (pure) ---

    #[test]
    fn allows_the_usual_requests() {
        assert!(check_request("GET", "/v1/pools", 0).is_ok());
        assert!(check_request("POST", "/v1/pools/%C3%84rzte/leave", 0).is_ok());
        assert!(check_request("GET", "/v1/pools/x/history?limit=50&path=a/../b", 0).is_ok());
        assert!(check_request("DELETE", "/v1/remote", 0).is_ok());
        assert!(check_request("PUT", "/v1/device/name", MAX_BODY).is_ok());
    }

    #[test]
    fn allows_the_conflict_routes() {
        assert!(check_request("GET", "/v1/pools/p/conflicts", 0).is_ok());
        assert!(check_request("GET", "/v1/pools/p/conflicts/diff?path=a%20b%23.txt", 0).is_ok());
        assert!(check_request("POST", "/v1/pools/p/conflicts/resolve", 0).is_ok());
        // a bulk request of ~3000 items (about 300 bytes each) fits the limit
        assert!(check_request("POST", "/v1/pools/p/conflicts/resolve", 3000 * 300).is_ok());
    }

    #[test]
    fn conflict_resolve_gets_the_long_timeout() {
        assert_eq!(
            timeout_for("POST", "/v1/pools/p/conflicts/resolve"),
            LONG_TIMEOUT
        );
        assert_eq!(
            timeout_for("POST", "/v1/pools/%C3%84rzte/conflicts/resolve/"),
            LONG_TIMEOUT
        );
        assert_eq!(timeout_for("GET", "/v1/pools/p/conflicts/resolve"), TIMEOUT);
        assert_eq!(
            timeout_for("GET", "/v1/pools/p/conflicts/diff?path=x"),
            TIMEOUT
        );
        assert_eq!(timeout_for("POST", "/v1/pools/conflicts/resolve"), TIMEOUT);
        assert_eq!(
            timeout_for("POST", "/v1/pools/a/b/conflicts/resolve"),
            TIMEOUT
        );
    }

    /// The explorer and the restores that run in the daemon: only what may
    /// wait for a list from the hub gets the long limit.
    #[test]
    fn explorer_and_restore_job_routes() {
        for (method, path, limit) in [
            ("POST", "/v1/explorer/states", LONG_TIMEOUT),
            ("POST", "/v1/explorer/browse", TIMEOUT),
            ("POST", "/v1/explorer/history", TIMEOUT),
            ("POST", "/v1/restore/preview", LONG_TIMEOUT),
            ("POST", "/v1/restore/start", TIMEOUT),
            ("GET", "/v1/restore/job?pool=%C3%84rzte", TIMEOUT),
            ("POST", "/v1/restore/cancel", TIMEOUT),
        ] {
            assert!(check_request(method, path, 0).is_ok(), "{method} {path}");
            assert_eq!(timeout_for(method, path), limit, "{method} {path}");
        }
        assert_eq!(timeout_for("GET", "/v1/restore/preview"), TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/restore/preview/"), LONG_TIMEOUT);
    }

    fn refused(method: &str, path: &str, body: usize) {
        let e = check_request(method, path, body).unwrap_err();
        assert_eq!(e.kind, "refused", "{method} {path}: {e:?}");
    }

    #[test]
    fn refuses_what_the_gui_must_not_reach() {
        refused("PATCH", "/v1/pools", 0);
        refused("get", "/v1/pools", 0);
        refused("GET", "/v2/pools", 0);
        refused("GET", "/rest/system/status", 0);
        refused("GET", "v1/pools", 0);
        refused("GET", "/v1/../rest", 0);
        refused("GET", "/v1/pools/%2e%2E/x", 0);
        refused("GET", "/v1/pools/./x", 0);
        refused("POST", "/v1/remote/serve", 0);
        refused("POST", "/v1/remote/serve/", 0);
        refused("POST", "/v1/remote/%73erve", 0);
        refused("POST", "/v1//remote/serve", 0);
        // spec §7: backup init (passphrase, paper key) stays out of the GUI;
        // the watch stream has its own command
        refused("POST", "/v1/backup/init", 0);
        refused("POST", "/v1/backup/init/", 0);
        refused("POST", "/v1/backup/%69nit", 0);
        refused("GET", "/v1/watch", 0);
        refused("GET", "/v1/watch?x=1", 0);
        // for the command line and older windows
        refused("POST", "/v1/restore", 0);
        refused("POST", "/v1/restore/", 0);
        refused("POST", "/v1/%72estore?x=1", 0);
        refused("POST", "/v1/versions", 0);
        refused("GET", "/v1/pools/a b", 0);
        refused("GET", "/v1/pools/a\nb", 0);
        refused("GET", "/v1/pools#x", 0);
        refused("GET", "/v1/pools/%zz", 0);
        refused("GET", &format!("/v1/{}", "a".repeat(MAX_PATH)), 0);
        refused("POST", "/v1/pools", MAX_BODY + 1);
    }

    #[test]
    fn long_routes_get_the_long_timeout() {
        assert_eq!(timeout_for("POST", "/v1/restore/preview"), LONG_TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/backup/run"), LONG_TIMEOUT);
        assert_eq!(timeout_for("GET", "/v1/backup/hub-settings"), LONG_TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/backup/hub-settings"), LONG_TIMEOUT);
        // a test mail may take the daemon's whole 2-minute mail timeout
        assert_eq!(timeout_for("POST", "/v1/notify/test"), LONG_TIMEOUT);
        assert_eq!(timeout_for("GET", "/v1/backup/run"), TIMEOUT);
        assert_eq!(timeout_for("GET", "/v1/pools"), TIMEOUT);
    }

    /// Review P4-85b1: the daemon routes the decoded path, so a trailing
    /// slash, an escape or a query must not cut a backup run to 30 s.
    #[test]
    fn the_timeout_is_matched_on_the_normalised_route() {
        assert_eq!(timeout_for("POST", "/v1/backup/run/"), LONG_TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/backup/%72un"), LONG_TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/backup/%72un/?x=1"), LONG_TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/backup/run?dry=1"), LONG_TIMEOUT);
        assert_eq!(timeout_for("GET", "/v1/backup/%72un/"), TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/backup/runx"), TIMEOUT);
        assert_eq!(timeout_for("POST", "/v1/%zz"), TIMEOUT);
    }

    // --- response parsing (pure, mirrors internal/api/client.go) ---

    #[test]
    fn notes_unescape_like_go_query_unescape() {
        assert_eq!(decode_note("a+b%20c").as_deref(), Some("a b c"));
        assert_eq!(decode_note("%C3%A4rger").as_deref(), Some("ärger"));
        assert_eq!(decode_note("100%"), None);
        assert_eq!(decode_note("%zz"), None);
        assert_eq!(decode_note("%FF"), None); // not UTF-8
    }

    #[test]
    fn success_bodies() {
        let ok = parse_response(200, vec!["n".into()], br#"{"a":1}"#).unwrap();
        assert_eq!(
            ok,
            ApiOk {
                status: 200,
                body: json!({"a": 1}),
                notes: vec!["n".into()]
            }
        );
        assert_eq!(
            parse_response(200, vec![], b"").unwrap().body,
            serde_json::Value::Null
        );
        assert_eq!(
            parse_response(200, vec![], b"\n").unwrap().body,
            serde_json::Value::Null
        );
        assert_eq!(
            parse_response(200, vec![], b"nonsense").unwrap_err().kind,
            "internal"
        );
    }

    #[test]
    fn typed_errors_keep_kind_message_and_code() {
        let e = parse_response(
            409,
            vec![],
            br#"{"kind":"conflict","error":"denied","code":"remote_settings_denied"}"#,
        )
        .unwrap_err();
        assert_eq!(
            e,
            ApiErr {
                kind: "conflict".into(),
                message: "denied".into(),
                code: Some("remote_settings_denied".into())
            }
        );
        let e = parse_response(400, vec![], br#"{"kind":"usage","error":"bad"}"#).unwrap_err();
        assert_eq!(e.code, None);
    }

    #[test]
    fn daemon_starting_is_internal_with_its_message() {
        let body = br#"{"kind":"internal","error":"blackup daemon is starting (waiting for Syncthing), try again shortly"}"#;
        let e = parse_response(503, vec![], body).unwrap_err();
        assert_eq!(e.kind, "internal");
        assert!(e.message.starts_with("blackup daemon is starting"));
    }

    #[test]
    fn untyped_errors_become_internal_with_the_status_line() {
        let e = parse_response(500, vec![], b"<html>").unwrap_err();
        assert_eq!(e, ApiErr::new("internal", "500 Internal Server Error"));
        let e = parse_response(404, vec![], br#"{"kind":"","error":"x"}"#).unwrap_err();
        assert_eq!(e.message, "404 Not Found");
    }

    // --- against a fake daemon ---

    #[tokio::test]
    async fn forwards_method_path_body_and_collects_notes() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Full {
                status: 200,
                headers: vec![
                    ("Content-Type".into(), "application/json".into()),
                    ("Blackup-Note".into(), "first+note".into()),
                    ("Blackup-Note".into(), "%C3%A4".into()),
                ],
                body: br#"{"id":"abc"}"#.to_vec(),
            }]),
        );
        let ok = call(
            &sock,
            "POST",
            "/v1/pools",
            Some(&json!({"name": "p", "path": "/x"})),
        )
        .await
        .unwrap();
        assert_eq!(ok.body, json!({"id": "abc"}));
        assert_eq!(ok.notes, vec!["first note".to_string(), "ä".to_string()]);
        let reqs = d.requests.lock().unwrap().clone();
        assert_eq!(reqs.len(), 1);
        assert_eq!(reqs[0].method, "POST");
        assert_eq!(reqs[0].target, "/v1/pools");
        assert_eq!(reqs[0].header("content-type"), Some("application/json"));
        assert_eq!(reqs[0].header("host"), Some("blackup"));
        let sent: serde_json::Value = serde_json::from_slice(&reqs[0].body).unwrap();
        assert_eq!(sent, json!({"name": "p", "path": "/x"}));
    }

    #[tokio::test]
    async fn typed_error_from_the_daemon() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::json(
                404,
                r#"{"kind":"not_found","error":"no pool x"}"#,
            )]),
        );
        let e = call(&sock, "GET", "/v1/pools/x", None).await.unwrap_err();
        assert_eq!(e, ApiErr::new("not_found", "no pool x"));
    }

    #[tokio::test]
    async fn refused_requests_never_reach_the_socket() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let d = FakeDaemon::start(&sock, queue(vec![]));
        let e = call(&sock, "POST", "/v1/remote/serve", None)
            .await
            .unwrap_err();
        assert_eq!(e.kind, "refused");
        assert!(d.requests.lock().unwrap().is_empty());
    }

    #[tokio::test]
    async fn missing_socket_is_unreachable() {
        let dir = tempfile::tempdir().unwrap();
        let e = call(&dir.path().join("none.sock"), "GET", "/v1/status", None)
            .await
            .unwrap_err();
        assert_eq!(e.kind, "unreachable");
        assert!(
            e.message.starts_with("blackup daemon is not reachable"),
            "{}",
            e.message
        );
    }

    /// S1: candidate 1 is a live socket of another user and nothing else
    /// answers: the real request path never dials it.
    #[tokio::test]
    async fn api_never_dials_foreign_first_socket() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let d = FakeDaemon::start(&sock, queue(vec![Reply::json(200, "{}")]));
        // SAFETY: getuid has no preconditions and cannot fail.
        let uid = unsafe { libc::getuid() };
        // the socket is ours, so pick for another uid: it looks foreign
        let picked = crate::platform::pick_socket(std::slice::from_ref(&sock), uid + 1);
        let e = call_resolved(picked, "GET", "/v1/status", None)
            .await
            .unwrap_err();
        assert_eq!(e.kind, "unreachable", "{e:?}");
        assert!(
            e.message.ends_with(&format!(
                "socket {} belongs to another user",
                sock.display()
            )),
            "{}",
            e.message
        );
        assert!(
            d.requests.lock().unwrap().is_empty(),
            "dialed a foreign socket"
        );
    }

    /// S1: a regular file at candidate 1 is never dialed.
    #[tokio::test]
    async fn api_never_dials_non_socket_first() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("blackup.sock");
        std::fs::write(&file, b"").unwrap();
        // SAFETY: getuid has no preconditions and cannot fail.
        let uid = unsafe { libc::getuid() };
        let picked = crate::platform::pick_socket(std::slice::from_ref(&file), uid);
        let e = call_resolved(picked, "GET", "/v1/status", None)
            .await
            .unwrap_err();
        assert_eq!(e.kind, "unreachable", "{e:?}");
        assert!(
            e.message
                .ends_with(&format!("socket {} is not a socket", file.display())),
            "{}",
            e.message
        );
    }

    /// Review P4-85a: a daemon that dies in the middle of its answer is
    /// unreachable (the UI offers to start it), not an internal error.
    #[tokio::test]
    async fn a_daemon_closing_mid_answer_is_unreachable() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let _d = FakeDaemon::start(
            &sock,
            queue(vec![Reply::Truncated {
                status: 200,
                body: br#"{"pools":[{"id":"abc"}]}"#.to_vec(),
                sent: 5,
            }]),
        );
        let e = call(&sock, "GET", "/v1/pools", None).await.unwrap_err();
        assert_eq!(e.kind, "unreachable", "{e:?}");
        assert!(
            e.message.starts_with("blackup daemon is not reachable"),
            "{}",
            e.message
        );
    }

    #[tokio::test]
    async fn a_hanging_daemon_times_out() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let _d = FakeDaemon::start(&sock, queue(vec![Reply::Hang]));
        let limits = Limits {
            timeout: Duration::from_millis(200),
            max_response: MAX_RESPONSE,
        };
        let e = call_with(&sock, "GET", "/v1/status", None, limits)
            .await
            .unwrap_err();
        assert_eq!(e.kind, "timeout");
    }

    #[tokio::test]
    async fn an_oversized_answer_is_refused() {
        let dir = tempfile::tempdir().unwrap();
        let sock = dir.path().join("blackup.sock");
        let big = format!("[{}]", "1,".repeat(600) + "1");
        let _d = FakeDaemon::start(&sock, queue(vec![Reply::json(200, &big)]));
        let limits = Limits {
            timeout: TIMEOUT,
            max_response: 1000,
        };
        let e = call_with(&sock, "GET", "/v1/pools", None, limits)
            .await
            .unwrap_err();
        assert_eq!(e.kind, "internal");
        assert_eq!(e.code.as_deref(), Some(ANSWER_TOO_LARGE));
        assert!(e.message.contains("answer"), "{}", e.message);
    }
}
