"""Polling with a deadline; the only way the desktop suite waits."""
import time


class Timeout(AssertionError):
    pass


def until(fn, timeout, what, interval=0.3, clock=time.monotonic, sleep=time.sleep,
          retry_on=(LookupError,)):
    end = clock() + timeout
    last = None
    while True:
        try:
            v = fn()
            if v:
                return v
            last = v
        except retry_on as e:  # "not there yet"
            last = f"{type(e).__name__}: {e}"
        if clock() >= end:
            raise Timeout(f"timed out after {timeout:.0f}s waiting for {what}; last: {last!r}")
        sleep(interval)
