//! Incremental parser for server-sent events (the subset blackup uses:
//! event, data, comments; id and retry are ignored).

#[derive(Debug, Clone, PartialEq)]
pub struct SseEvent {
    /// "message" when the event had no event: line.
    pub event: String,
    pub data: String,
}

#[derive(Debug, PartialEq)]
pub struct LineTooLong;

impl std::fmt::Display for LineTooLong {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "the watch stream sent an overlong line")
    }
}

/// Default line limit: a WatchEvent is small; this only stops a runaway.
pub const MAX_LINE: usize = 1 << 20;

pub struct SseParser {
    buf: Vec<u8>,
    /// The previous chunk ended in '\r': a '\n' at the start of the next
    /// one belongs to that line end.
    skip_lf: bool,
    event: String,
    data: Vec<String>,
    max_line: usize,
}

impl Default for SseParser {
    fn default() -> Self {
        Self::new()
    }
}

impl SseParser {
    pub fn new() -> SseParser {
        Self::with_max_line(MAX_LINE)
    }

    pub fn with_max_line(max_line: usize) -> SseParser {
        SseParser {
            buf: Vec::new(),
            skip_lf: false,
            event: String::new(),
            data: Vec::new(),
            max_line,
        }
    }

    /// Feeds bytes; returns the events completed by them.
    pub fn feed(&mut self, chunk: &[u8]) -> Result<Vec<SseEvent>, LineTooLong> {
        let mut out = Vec::new();
        for &b in chunk {
            if self.skip_lf {
                self.skip_lf = false;
                if b == b'\n' {
                    continue;
                }
            }
            match b {
                b'\n' | b'\r' => {
                    self.skip_lf = b == b'\r';
                    let line = String::from_utf8_lossy(&std::mem::take(&mut self.buf)).into_owned();
                    if let Some(ev) = self.line(&line) {
                        out.push(ev);
                    }
                }
                _ => {
                    if self.buf.len() >= self.max_line {
                        return Err(LineTooLong);
                    }
                    self.buf.push(b);
                }
            }
        }
        Ok(out)
    }

    fn line(&mut self, line: &str) -> Option<SseEvent> {
        if line.is_empty() {
            let event = std::mem::take(&mut self.event);
            let data = std::mem::take(&mut self.data);
            if data.is_empty() {
                return None;
            }
            let event = if event.is_empty() {
                "message".to_string()
            } else {
                event
            };
            return Some(SseEvent {
                event,
                data: data.join("\n"),
            });
        }
        if line.starts_with(':') {
            return None;
        }
        let (field, value) = match line.split_once(':') {
            Some((f, v)) => (f, v.strip_prefix(' ').unwrap_or(v)),
            None => (line, ""),
        };
        match field {
            "event" => self.event = value.to_string(),
            "data" => self.data.push(value.to_string()),
            _ => {}
        }
        None
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ev(event: &str, data: &str) -> SseEvent {
        SseEvent {
            event: event.into(),
            data: data.into(),
        }
    }

    #[test]
    fn one_event() {
        let mut p = SseParser::new();
        assert_eq!(
            p.feed(b"event: change\ndata: {\"rev\":1}\n\n").unwrap(),
            vec![ev("change", "{\"rev\":1}")]
        );
    }

    #[test]
    fn crlf_and_lone_cr_line_ends() {
        let mut p = SseParser::new();
        assert_eq!(
            p.feed(b"event: change\r\ndata: a\r\n\r\n").unwrap(),
            vec![ev("change", "a")]
        );
        assert_eq!(p.feed(b"data: b\r\r").unwrap(), vec![ev("message", "b")]);
    }

    #[test]
    fn split_at_every_byte() {
        let input = b"event: change\r\ndata: {\"boot\":\"\xc3\xa4\"}\r\n\r\n: ping\r\n\r\nevent: change\ndata: 2\n\n";
        let mut p = SseParser::new();
        let mut got = Vec::new();
        for b in input.iter() {
            got.extend(p.feed(std::slice::from_ref(b)).unwrap());
        }
        assert_eq!(
            got,
            vec![ev("change", "{\"boot\":\"ä\"}"), ev("change", "2")]
        );
    }

    #[test]
    fn comments_and_unknown_fields_are_ignored() {
        let mut p = SseParser::new();
        assert!(p.feed(b": ping\n\n").unwrap().is_empty());
        assert_eq!(
            p.feed(b"id: 7\nretry: 10\nfoo\ndata:x\n\n").unwrap(),
            vec![ev("message", "x")]
        );
    }

    #[test]
    fn multi_line_data_is_joined_with_newlines() {
        let mut p = SseParser::new();
        assert_eq!(
            p.feed(b"data: a\ndata:  b\ndata\n\n").unwrap(),
            vec![ev("message", "a\n b\n")]
        );
    }

    #[test]
    fn an_event_without_data_is_not_dispatched_and_does_not_leak() {
        let mut p = SseParser::new();
        assert!(p.feed(b"event: change\n\n").unwrap().is_empty());
        assert_eq!(p.feed(b"data: z\n\n").unwrap(), vec![ev("message", "z")]);
    }

    #[test]
    fn overlong_lines_fail() {
        let mut p = SseParser::with_max_line(16);
        assert!(p.feed(b"data: 0123456789abcdef").is_err());
    }
}
