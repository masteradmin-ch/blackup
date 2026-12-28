//! A scriptable fake blackup daemon on a Unix socket, for the forwarder and
//! watch tests. One request per connection, like the GUI's own client.

use std::collections::VecDeque;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};

use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::{UnixListener, UnixStream};
use tokio::sync::mpsc;
use tokio::task::JoinHandle;

#[derive(Debug, Clone)]
pub struct RawRequest {
    pub method: String,
    pub target: String,
    pub headers: Vec<(String, String)>,
    pub body: Vec<u8>,
}

impl RawRequest {
    pub fn header(&self, name: &str) -> Option<&str> {
        self.headers
            .iter()
            .find(|(k, _)| k.eq_ignore_ascii_case(name))
            .map(|(_, v)| v.as_str())
    }
}

pub enum Reply {
    /// A complete answer with Content-Length.
    Full {
        status: u16,
        headers: Vec<(String, String)>,
        body: Vec<u8>,
    },
    /// A chunked text/event-stream answer: every received Vec is one chunk;
    /// the stream ends cleanly when the sender is dropped.
    Stream {
        status: u16,
        chunks: mpsc::UnboundedReceiver<Vec<u8>>,
    },
    /// Read the request, never answer.
    Hang,
    /// Announce `body` with its full Content-Length, send only its first
    /// `sent` bytes, then close the connection (a daemon dying mid-answer).
    Truncated {
        status: u16,
        body: Vec<u8>,
        sent: usize,
    },
}

impl Reply {
    pub fn json(status: u16, body: &str) -> Reply {
        Reply::Full {
            status,
            headers: vec![("Content-Type".into(), "application/json".into())],
            body: body.as_bytes().to_vec(),
        }
    }
}

/// A handler that hands out the given replies in order, then 404s.
pub fn queue(replies: Vec<Reply>) -> impl Fn(&RawRequest) -> Reply + Send + Sync + 'static {
    let q = Mutex::new(VecDeque::from(replies));
    move |_| {
        q.lock().unwrap().pop_front().unwrap_or_else(|| {
            Reply::json(404, r#"{"kind":"not_found","error":"no more replies"}"#)
        })
    }
}

type Handler = Arc<dyn Fn(&RawRequest) -> Reply + Send + Sync>;

pub struct FakeDaemon {
    pub socket: PathBuf,
    pub requests: Arc<Mutex<Vec<RawRequest>>>,
    task: JoinHandle<()>,
}

impl FakeDaemon {
    /// Listens on `socket` (its folder must exist; a leftover file is removed).
    pub fn start(
        socket: &Path,
        handler: impl Fn(&RawRequest) -> Reply + Send + Sync + 'static,
    ) -> FakeDaemon {
        let _ = std::fs::remove_file(socket);
        let listener = UnixListener::bind(socket).expect("bind fake daemon");
        let requests = Arc::new(Mutex::new(Vec::new()));
        let handler: Handler = Arc::new(handler);
        let reqs = requests.clone();
        let task = tokio::spawn(async move {
            while let Ok((stream, _)) = listener.accept().await {
                let (h, r) = (handler.clone(), reqs.clone());
                tokio::spawn(async move {
                    let _ = serve(stream, h, r).await;
                });
            }
        });
        FakeDaemon {
            socket: socket.to_path_buf(),
            requests,
            task,
        }
    }

    /// Stops accepting and removes the socket file. Streams already being
    /// served end when their chunk sender is dropped.
    pub fn stop(self) {
        self.task.abort();
        let _ = std::fs::remove_file(&self.socket);
    }
}

fn reason(status: u16) -> &'static str {
    match status {
        200 => "OK",
        400 => "Bad Request",
        404 => "Not Found",
        409 => "Conflict",
        500 => "Internal Server Error",
        503 => "Service Unavailable",
        _ => "Status",
    }
}

fn find(hay: &[u8], needle: &[u8]) -> Option<usize> {
    hay.windows(needle.len()).position(|w| w == needle)
}

async fn serve(
    mut stream: UnixStream,
    handler: Handler,
    requests: Arc<Mutex<Vec<RawRequest>>>,
) -> std::io::Result<()> {
    let mut buf = Vec::new();
    let mut tmp = [0u8; 4096];
    let head_end = loop {
        if let Some(i) = find(&buf, b"\r\n\r\n") {
            break i + 4;
        }
        let n = stream.read(&mut tmp).await?;
        if n == 0 {
            return Ok(());
        }
        buf.extend_from_slice(&tmp[..n]);
    };
    let head = String::from_utf8_lossy(&buf[..head_end]).to_string();
    let mut lines = head.split("\r\n");
    let mut first = lines.next().unwrap_or("").split(' ');
    let method = first.next().unwrap_or("").to_string();
    let target = first.next().unwrap_or("").to_string();
    let headers: Vec<(String, String)> = lines
        .filter(|l| !l.is_empty())
        .filter_map(|l| l.split_once(':'))
        .map(|(k, v)| (k.trim().to_string(), v.trim().to_string()))
        .collect();
    let len = headers
        .iter()
        .find(|(k, _)| k.eq_ignore_ascii_case("content-length"))
        .and_then(|(_, v)| v.parse::<usize>().ok())
        .unwrap_or(0);
    let mut body = buf[head_end..].to_vec();
    while body.len() < len {
        let n = stream.read(&mut tmp).await?;
        if n == 0 {
            break;
        }
        body.extend_from_slice(&tmp[..n]);
    }
    let req = RawRequest {
        method,
        target,
        headers,
        body,
    };
    requests.lock().unwrap().push(req.clone());
    match handler(&req) {
        Reply::Full {
            status,
            headers,
            body,
        } => {
            let mut out = format!(
                "HTTP/1.1 {status} {}\r\nContent-Length: {}\r\nConnection: close\r\n",
                reason(status),
                body.len()
            );
            for (k, v) in headers {
                out.push_str(&format!("{k}: {v}\r\n"));
            }
            out.push_str("\r\n");
            stream.write_all(out.as_bytes()).await?;
            stream.write_all(&body).await?;
        }
        Reply::Stream { status, mut chunks } => {
            let head = format!(
                "HTTP/1.1 {status} {}\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n",
                reason(status)
            );
            stream.write_all(head.as_bytes()).await?;
            while let Some(c) = chunks.recv().await {
                if c.is_empty() {
                    continue;
                }
                stream
                    .write_all(format!("{:x}\r\n", c.len()).as_bytes())
                    .await?;
                stream.write_all(&c).await?;
                stream.write_all(b"\r\n").await?;
            }
            stream.write_all(b"0\r\n\r\n").await?;
        }
        Reply::Hang => std::future::pending::<()>().await,
        Reply::Truncated { status, body, sent } => {
            let head = format!(
                "HTTP/1.1 {status} {}\r\nContent-Type: application/json\r\nContent-Length: {}\r\n\r\n",
                reason(status),
                body.len()
            );
            stream.write_all(head.as_bytes()).await?;
            stream.write_all(&body[..sent.min(body.len())]).await?;
            stream.flush().await?;
            return stream.shutdown().await;
        }
    }
    stream.flush().await
}

/// Writes an executable file at p through a child process. Written by
/// this process, the file could be exec'd while another test thread is
/// between fork and exec and so still holds the inherited write fd:
/// exec then fails with ETXTBSY ("Text file busy"). A rename does not
/// help (the fd refers to the same inode). Here only `sh` ever has the
/// file open for writing, and it has exited before we return.
pub fn write_executable(p: &std::path::Path, content: &str) {
    use std::io::Write;
    use std::process::Stdio;
    let mut sh = std::process::Command::new("/bin/sh")
        .args(["-c", "cat > \"$1\" && chmod 755 \"$1\"", "sh"])
        .arg(p)
        .stdin(Stdio::piped())
        .spawn()
        .unwrap();
    sh.stdin
        .take()
        .unwrap()
        .write_all(content.as_bytes())
        .unwrap();
    assert!(sh.wait().unwrap().success(), "cannot write {}", p.display());
}
